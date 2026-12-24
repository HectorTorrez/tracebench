package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

// Draft is what a received trace says about the run, ready to become a case.
type Draft struct {
	Title   string                `json:"title"`
	History []project.ChatMessage `json:"history,omitempty"`
	Message string                `json:"message"`
	Prompt  string                `json:"prompt"` // empty when the trace has none
	Tools   []project.Tool        `json:"tools"`
	Notes   []string              `json:"notes"` // what the trace lacked or a case can't hold
}

const (
	maxDraftPrompt = project.MaxPrompt
)

// message covers the shapes instrumentations use: OpenTelemetry's parts, the content of
// the OpenAI and Anthropic APIs, and the prompts of the Vercel AI SDK.
type message struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	Parts      json.RawMessage `json:"parts"`
	ToolCallID string          `json:"tool_call_id"` // of an answer
	ToolCalls  []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Arguments any    `json:"arguments"`
		Function  struct {
			Name      string `json:"name"`
			Arguments any    `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls"`
}

func messages(text string) []message {
	var list []message
	if json.Unmarshal([]byte(text), &list) == nil {
		return list
	}
	var one struct {
		message
		System   json.RawMessage // these three are whole API requests and responses
		Messages []message
		Choices  []struct{ Message message }
	}
	if json.Unmarshal([]byte(text), &one) != nil {
		return nil
	}
	switch {
	case len(one.Messages) > 0 && one.System != nil:
		return append([]message{{Role: "system", Content: one.System}}, one.Messages...)
	case len(one.Messages) > 0:
		return one.Messages
	case len(one.Choices) > 0:
		return []message{one.Choices[0].Message}
	case one.Role != "":
		return []message{one.message}
	}
	return nil
}

// call is a tool call found in a trace, with what the tool answered.
type call struct {
	id, name string
	args     map[string]any // nil when unknown
	result   string
	answered bool
	failed   bool
	turn     string // the span of the model call that asked for it
}

// said is the content of a message.
type said struct {
	text    string
	waiting bool // it ends asking for a tool, so the text isn't a reply
	calls   []call
	answers []call
}

func (m message) read() said {
	var out said
	var texts []string
	if m.Role == "tool" && m.ToolCallID != "" {
		out.answers = []call{{id: m.ToolCallID, result: plain(m.Content)}}
		return out
	}
	for _, raw := range []json.RawMessage{m.Content, m.Parts} {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			texts = append(texts, text)
			continue
		}
		var list []struct {
			Type, Text, Content, Response, Result any
			ID, Name, ToolCallID, ToolName        string
			Arguments, Input, Args                any
			Output                                json.RawMessage
			UseID                                 string `json:"tool_use_id"`
			IsError                               bool   `json:"is_error"`
		}
		_ = json.Unmarshal(raw, &list) // an odd field doesn't spoil the rest
		for _, p := range list {
			switch p.Type {
			case "text", "input_text", "output_text", nil:
				for _, v := range []any{p.Text, p.Content} {
					if s, ok := v.(string); ok {
						texts = append(texts, s)
					}
				}
			case "tool_call", "tool_use", "tool-call":
				args := firstOf(p.Arguments, p.Input, p.Args)
				out.calls = append(out.calls, call{id: cmp.Or(p.ID, p.ToolCallID), name: cmp.Or(p.Name, p.ToolName), args: asArgs(args)})
				out.waiting = true
			case "tool_call_response", "tool_result", "tool-result":
				a := call{id: cmp.Or(p.ID, p.UseID, p.ToolCallID), failed: p.IsError}
				var sdk struct { // version 5 and later of the AI SDK
					Type  string
					Value json.RawMessage
				}
				if json.Unmarshal(p.Output, &sdk) == nil && sdk.Value != nil {
					a.result, a.failed = plain(sdk.Value), strings.HasPrefix(sdk.Type, "error")
				} else {
					b, _ := json.Marshal(firstOf(p.Response, p.Result, p.Content))
					a.result = plain(b)
				}
				out.answers = append(out.answers, a)
				out.waiting, texts = false, nil
			}
		}
	}
	for _, c := range m.ToolCalls {
		out.calls = append(out.calls, call{id: c.ID, name: cmp.Or(c.Function.Name, c.Name), args: asArgs(firstOf(c.Function.Arguments, c.Arguments))})
		out.waiting = true
	}
	out.text = strings.TrimSpace(strings.Join(texts, "\n"))
	return out
}

func firstOf(values ...any) any {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

// plain returns the text of a value: a string, a list of text parts, or else its JSON.
func plain(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var list []struct{ Type, Text string }
	if json.Unmarshal(raw, &list) == nil && len(list) > 0 && !slices.ContainsFunc(list, func(p struct{ Type, Text string }) bool { return p.Type != "text" }) {
		texts := make([]string, len(list))
		for i, p := range list {
			texts[i] = p.Text
		}
		return strings.Join(texts, "\n")
	}
	return string(raw)
}

// asArgs reads the arguments of a call, which some send as JSON inside a string.
func asArgs(v any) map[string]any {
	if s, ok := v.(string); ok {
		v = nil
		_ = json.Unmarshal([]byte(s), &v)
	}
	raw, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	args := make(map[string]any, len(raw))
	for k, v := range raw {
		args[cleanName(k)] = v
	}
	return args
}

// FromTrace reads the message, prompt and tools out of a received trace.
func FromTrace(t *trace.Trace) Draft {
	tools, complete := receivedTools(t.Spans)
	d := Draft{Tools: tools, Notes: []string{}}
	// The first model call holds the message as the agent got it.
	spans := slices.Clone(t.Spans)
	rank := map[string]int{trace.KindLLM: 0, trace.KindAgent: 1, trace.KindOther: 2}
	spans = slices.DeleteFunc(spans, func(s trace.Span) bool { return s.Kind == trace.KindTool })
	slices.SortStableFunc(spans, func(a, b trace.Span) int { return cmp.Compare(rank[a.Kind], rank[b.Kind]) })
	bare, unread, redacted := "", false, false
	for _, s := range spans {
		if d.Prompt == "" {
			d.Prompt = systemPrompt(s.Attrs["gen_ai.system_instructions"])
		}
		redacted = redacted || s.Attrs["user_prompt"] == "<REDACTED>"
		if d.Message != "" || s.Input == "" {
			continue
		}
		list := messages(s.Input)
		if s.Kind != trace.KindOther && !slices.ContainsFunc(list, func(m message) bool { return m.Role != "" }) {
			var v any
			_ = json.Unmarshal([]byte(s.Input), &v)
			switch v := v.(type) {
			case map[string]any, []any:
				unread = true
			case string:
				bare = cmp.Or(bare, strings.TrimSpace(v))
			default:
				bare = cmp.Or(bare, strings.TrimSpace(s.Input))
			}
		}
		var turns []project.ChatMessage
		for _, m := range list {
			switch m.Role {
			case "user":
				if text := m.read().text; text != "" {
					turns = append(turns, project.ChatMessage{Role: "user", Content: text})
				}
			case "assistant":
				s := m.read()
				if !s.waiting && s.text != "" {
					turns = append(turns, project.ChatMessage{Role: "assistant", Content: s.text})
				}
			case "system", "developer":
				if d.Prompt == "" {
					d.Prompt = m.read().text
				}
			}
		}
		lastUser := -1
		for i := len(turns) - 1; i >= 0; i-- {
			if turns[i].Role == "user" {
				lastUser = i
				break
			}
		}
		if lastUser >= 0 {
			d.Message = turns[lastUser].Content
			if lastUser > 0 {
				d.History = turns[:lastUser]
			}
		}
	}

	d.Message = cmp.Or(d.Message, bare)
	switch {
	case d.Message != "":
	case redacted:
		d.Notes = append(d.Notes, "Claude Code left the message out. Set OTEL_LOG_USER_PROMPTS=1 to include it.")
	case unread:
		d.Notes = append(d.Notes, "The message isn't in a format TraceBench can read. Look for it in the steps and copy it here.")
	default:
		d.Notes = append(d.Notes, "The trace doesn't include the message. Many SDKs leave it out unless you turn on content capture.")
	}
	d.Prompt = strings.TrimSpace(d.Prompt)
	if d.Prompt == "" {
		d.Notes = append(d.Notes, "The trace doesn't include the agent's prompt.")
	} else if len(d.Prompt) > maxDraftPrompt {
		d.Prompt = ""
		d.Notes = append(d.Notes, "The agent's prompt is longer than 128 KB, so it was left out.")
	}
	if !complete {
		d.Notes = append(d.Notes, "Some tool calls came without their arguments or their answer. Complete them in the project's tools.")
	}
	line, _, _ := strings.Cut(d.Message, "\n")
	if r := []rune(line); len(r) > 60 {
		line = string(r[:59]) + "…"
	}
	d.Title = cmp.Or(strings.TrimSpace(line), t.Name, "Received trace")
	return d
}

// systemPrompt reads instructions sent as text or as a list of parts.
func systemPrompt(s string) string {
	if !json.Valid([]byte(s)) {
		return s
	}
	return message{Content: json.RawMessage(s)}.read().text
}

var reNotName = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// cleanName fits a received name to the names a project accepts.
func cleanName(s string) string {
	s = reNotName.ReplaceAllString(s, "_")
	return cmp.Or(s[:min(len(s), 64)], "unnamed")
}

func toolName(s trace.Span) string {
	return cleanName(cmp.Or(s.Attrs["gen_ai.tool.name"], strings.TrimPrefix(s.Name, "execute_tool ")))
}

// modelCalls lists the tool calls the model asked for, from the messages of its steps.
// Later steps repeat the earlier calls and add their answers.
func modelCalls(spans []trace.Span) []call {
	var out []call
	seen := map[string]int{}  // some servers reuse ids, so with the name and arguments
	asked := map[string]int{} // by id, the latest
	for _, kind := range []string{trace.KindLLM, trace.KindAgent} {
		if len(out) > 0 {
			break // agent spans repeat the calls of the model
		}
		for _, s := range spans {
			if s.Kind != kind {
				continue
			}
			input := messages(s.Input)
			for i, m := range append(input, messages(s.Output)...) {
				said := m.read()
				for _, c := range said.calls {
					key := c.id + " " + callKey(c.name, c.args)
					if at, ok := seen[key]; ok && c.id != "" {
						asked[c.id] = at
						continue
					}
					if c.id == "" && i < len(input) {
						continue // can't tell it from the one already here
					}
					seen[key], asked[c.id] = len(out), len(out)
					c.name, c.turn = cleanName(c.name), s.ID
					out = append(out, c)
				}
				for _, a := range said.answers {
					if at, ok := asked[a.id]; ok && a.id != "" && !out[at].answered {
						out[at].result, out[at].failed, out[at].answered = a.result, a.failed, a.result != ""
					}
				}
			}
		}
	}
	return out
}

func callKey(name string, args map[string]any) string {
	b, _ := json.Marshal(args)
	return cleanName(name) + " " + string(b)
}

// toolCalls lists the calls of a trace and whether they come from the tools' own spans,
// in the order of those. Provider instrumentations send no such spans: then the calls
// are the ones in the model's messages, which also complete spans without content.
func toolCalls(spans []trace.Span) (calls []call, own bool) {
	asked := modelCalls(spans)
	find := map[string][]int{}
	for i, c := range asked {
		for _, key := range []string{"id " + c.id, "args " + callKey(c.name, c.args), "name " + c.name} {
			find[key] = append(find[key], i)
		}
	}
	used := make([]bool, len(asked))
	match := func(key string) (call, bool) {
		for list := find[key]; len(list) > 0; list = find[key] {
			find[key] = list[1:]
			if !used[list[0]] {
				used[list[0]] = true
				return asked[list[0]], true
			}
		}
		return call{}, false
	}
	// Claude Code marks a failure on the step inside the tool's.
	failed := map[string]string{}
	for _, s := range spans {
		if s.Name == "claude_code.tool.execution" && s.Status == "error" {
			failed[s.ParentID] = s.Output
		}
	}
	for _, s := range spans {
		if s.Kind != trace.KindTool {
			continue
		}
		c := call{id: s.Attrs["gen_ai.tool.call.id"], name: toolName(s), args: asArgs(s.Input), result: s.Output, answered: s.Output != "", failed: s.Status == "error"}
		if reason, ok := failed[s.ID]; ok {
			c.failed, c.result, c.answered = true, cmp.Or(c.result, reason), true
		}
		m, ok := call{}, false
		if c.id != "" {
			m, ok = match("id " + c.id)
		}
		if !ok && c.args != nil {
			m, ok = match("args " + callKey(c.name, c.args))
		} else if !ok {
			m, ok = match("name " + c.name)
		}
		if ok && c.args == nil {
			c.args = m.args
		}
		if ok && !c.answered {
			c.result, c.answered, c.failed = m.result, m.answered, c.failed || m.failed
		}
		calls = append(calls, c)
	}
	if calls == nil {
		return asked, false
	}
	return calls, true
}

// descriptions reads the tools that were offered to the model, by name.
func descriptions(spans []trace.Span) map[string]string {
	out, last := map[string]string{}, ""
	for _, s := range spans {
		text := s.Attrs["gen_ai.tool.definitions"]
		if text == last {
			continue
		}
		last = text
		var list []json.RawMessage
		_ = json.Unmarshal([]byte(text), &list)
		for _, raw := range list {
			var quoted string
			if json.Unmarshal(raw, &quoted) == nil { // the AI SDK sends each one as a string
				raw = json.RawMessage(quoted)
			}
			type named struct{ Name, Description string }
			var d struct {
				named
				Function named
			}
			_ = json.Unmarshal(raw, &d)
			if name := cmp.Or(d.Name, d.Function.Name); name != "" {
				out[cleanName(name)] = cmp.Or(d.Description, d.Function.Description)
			}
		}
	}
	return out
}

// receivedTools rebuilds the tools from their calls: each answer becomes a test
// response for the same arguments. It reports whether every call had both.
func receivedTools(spans []trace.Span) (tools []project.Tool, complete bool) {
	calls, _ := toolCalls(spans)
	offered := descriptions(spans)
	for _, s := range spans {
		if d := s.Attrs["gen_ai.tool.description"]; d != "" && s.Kind == trace.KindTool {
			offered[toolName(s)] = d
		}
	}
	tools, complete = []project.Tool{}, true
	at := map[string]int{}
	count := map[string]int{}
	uses := map[string]int{} // by tool and parameter
	responses := map[string][]project.Response{}
	for _, c := range calls {
		i, ok := at[c.name]
		if !ok {
			i = len(tools)
			at[c.name] = i
			tools = append(tools, project.Tool{Name: c.name, Params: []project.Param{}, Responses: []project.Response{},
				Description: cmp.Or(offered[c.name], strings.ReplaceAll(c.name, "_", " "))})
		}
		t := &tools[i]
		complete = complete && c.args != nil && c.answered
		count[c.name]++
		when := map[string]string{}
		for _, k := range slices.Sorted(maps.Keys(c.args)) {
			kind, value := "string", ""
			switch v := c.args[k].(type) {
			case string:
				value = v
			case float64:
				kind, value = "number", strconv.FormatFloat(v, 'f', -1, 64)
			case bool:
				kind, value = "boolean", strconv.FormatBool(v)
			case map[string]any:
				kind = "object"
				if b, err := json.Marshal(v); err == nil {
					value = string(b)
				}
			case []any:
				kind = "array"
				if b, err := json.Marshal(v); err == nil {
					value = string(b)
				}
			}
			if strings.TrimSpace(value) != "" {
				when[k] = value
			}
			use := c.name + " " + k
			if uses[use] == 0 {
				t.Params = append(t.Params, project.Param{Name: k, Type: kind})
			}
			uses[use]++
		}
		responses[c.name] = append(responses[c.name], project.Response{When: when, Result: c.result, Error: c.failed})
	}
	for i := range tools {
		t := &tools[i]
		t.Responses = mergeResponses(nil, responses[t.Name])
		for j := range t.Params {
			p := &t.Params[j]
			p.Required = uses[t.Name+" "+p.Name] == count[t.Name]
		}
	}
	return tools, complete
}

// mergeResponses puts each new response before the less specific ones, which would hide
// it. The first answer to the same arguments stays, because a test response can't
// change over time.
func mergeResponses(old, in []project.Response) []project.Response {
	seen := map[string]bool{}
	repeated := func(r project.Response) bool {
		key, _ := json.Marshal(r.When)
		was := seen[string(key)]
		seen[string(key)] = true
		return was
	}
	for _, r := range old {
		repeated(r)
	}
	in = slices.DeleteFunc(slices.Clone(in), repeated)
	slices.SortStableFunc(in, func(a, b project.Response) int { return cmp.Compare(len(b.When), len(a.When)) })
	out := make([]project.Response, 0, len(old)+len(in))
	for _, r := range old {
		n := slices.IndexFunc(in, func(r2 project.Response) bool { return len(r2.When) <= len(r.When) })
		if n < 0 {
			n = len(in)
		}
		out, in = append(append(out, in[:n]...), r), in[n:]
	}
	return append(out, in...)
}

// AddTools merges the tools of a received trace into a project's own.
func AddTools(p *project.Project, tools []project.Tool) {
	at := map[string]int{}
	for i, t := range p.Tools {
		at[t.Name] = i
	}
	for _, in := range tools {
		i, ok := at[in.Name]
		if !ok {
			p.Tools = append(p.Tools, in)
			continue
		}
		t := &p.Tools[i]
		known := map[string]bool{}
		for _, a := range t.Params {
			known[a.Name] = true
		}
		for _, a := range in.Params {
			if !known[a.Name] {
				a.Required = false
				t.Params = append(t.Params, a)
			}
		}
		t.Responses = mergeResponses(t.Responses, in.Responses)
	}
}

// EvaluateReceived scores a received trace with the checks of a case, to show
// whether they catch what went wrong.
func EvaluateReceived(s project.Setup, t *trace.Trace) []trace.Check {
	found, own := toolCalls(t.Spans)
	var calls []effect
	did := func(c call, turn string) {
		calls = append(calls, effect{tool: c.name, args: c.args, turnID: turn, failed: c.failed})
	}
	turn, last, reply := "", "", ""
	for _, sp := range t.Spans {
		switch sp.Kind {
		case trace.KindLLM:
			turn, last, reply = sp.ID, sp.ID, receivedReply(sp)
		case trace.KindTool:
			last, reply = cmp.Or(turn, sp.ID), ""
			did(found[0], last)
			found = found[1:]
		}
	}
	if !own {
		for _, c := range found {
			did(c, c.turn)
		}
	}
	// Some frameworks only put the final answer on the agent span.
	for _, sp := range t.Spans {
		if reply == "" && sp.Kind == trace.KindAgent {
			reply = receivedReply(sp)
			last = cmp.Or(last, sp.ID)
		}
	}
	return score(s, calls, last, reply)
}

func receivedReply(s trace.Span) string {
	if s.Status == "error" {
		return ""
	}
	list := messages(s.Output)
	if len(list) == 0 {
		return strings.TrimSpace(s.Output)
	}
	said := list[len(list)-1].read()
	if said.waiting {
		return ""
	}
	return said.text
}

func formatResult(raw json.RawMessage) string {
	var text string
	if len(raw) == 0 || json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}

// forkReceived replays a received OTLP trace up to (not including) the model span spanID
// (or the first model span if spanID is empty), then lets m continue under prompt.
func forkReceived(ctx context.Context, m Model, parent *trace.Trace, spanID, prompt string) (*trace.Trace, error) {
	targetIdx := -1
	for i, s := range parent.Spans {
		if s.Kind != trace.KindLLM {
			continue
		}
		if spanID == "" || s.ID == spanID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return nil, ErrNotForkable
	}
	target := parent.Spans[targetIdx]
	draft := FromTrace(parent)
	origPrompt := cmp.Or(spanPrompt(target), draft.Prompt)
	userMsg, prefix := receivedPrefix(parent, targetIdx, origPrompt)
	if userMsg == "" && target.Input != "" {
		userMsg = draft.Message
	}
	if userMsg == "" {
		return nil, ErrNoTraceContent
	}
	setup := project.Setup{
		Tools: forkTools(parent.Spans),
		Case: project.Case{
			Title:   draft.Title,
			Message: userMsg,
			TraceID: parent.ID,
		},
	}
	t, err := run(ctx, m, prompt, setup, prefix)
	if err != nil {
		return nil, err
	}
	t.ForkedFrom, t.ForkSpan = parent.ID, target.ID
	return t, nil
}

// spanPrompt reads the system prompt of a single span, from attributes or its messages.
func spanPrompt(s trace.Span) string {
	if p := strings.TrimSpace(systemPrompt(s.Attrs["gen_ai.system_instructions"])); p != "" {
		return p
	}
	for _, m := range messages(s.Input) {
		if m.Role == "system" || m.Role == "developer" {
			if p := strings.TrimSpace(m.read().text); p != "" {
				return p
			}
		}
	}
	return ""
}

// receivedPrefix extracts the user message and prior tool-calling turns from the target
// LLM span's input, enriched with timing and usage from earlier spans when present.
func receivedPrefix(parent *trace.Trace, targetIdx int, origPrompt string) (string, []recorded) {
	target := parent.Spans[targetIdx]
	var userMsg string
	var prefix []recorded
	var callIDs []string
	byID := map[string]int{}

	for _, m := range messages(target.Input) {
		said := m.read()
		if len(said.answers) > 0 {
			for _, a := range said.answers {
				at := -1
				if a.id != "" {
					if idx, ok := byID[a.id]; ok {
						at = idx
					}
				}
				if at < 0 {
					for j := len(prefix) - 1; j >= 0; j-- {
						if prefix[j].tool.Name == "" {
							at = j
							break
						}
					}
				}
				if at >= 0 {
					status := "ok"
					if a.failed {
						status = "error"
					}
					prefix[at].tool = trace.Span{Name: prefix[at].turn.Call.Name, Status: status, Output: a.result}
				}
			}
			continue
		}
		switch m.Role {
		case "user":
			if said.text != "" {
				userMsg = said.text
				prefix, callIDs, byID = nil, nil, map[string]int{}
			}
		case "assistant":
			for j, c := range said.calls {
				text := ""
				if j == 0 {
					text = said.text
				}
				name := cleanName(c.name)
				args := c.args
				if args == nil {
					args = map[string]any{}
				}
				rec := recorded{
					system: origPrompt,
					turn: Turn{
						Decision: Decision{Thought: text, Text: text, Call: &Call{Name: name, Args: args}},
						Model:    target.Name,
					},
				}
				if c.id != "" {
					byID[c.id] = len(prefix)
				}
				prefix = append(prefix, rec)
				callIDs = append(callIDs, c.id)
			}
		}
	}

	var prevLLMs, prevTools []trace.Span
	for _, s := range parent.Spans[:targetIdx] {
		switch s.Kind {
		case trace.KindLLM:
			prevLLMs = append(prevLLMs, s)
		case trace.KindTool:
			prevTools = append(prevTools, s)
		}
	}
	if len(prevLLMs) == len(prefix) {
		for i, s := range prevLLMs {
			prefix[i].turn.Model = s.Name
			prefix[i].turn.LatencyMs = s.EndMs - s.StartMs
			prefix[i].turn.TokensIn = s.TokensIn
			prefix[i].turn.TokensOut = s.TokensOut
			prefix[i].turn.CostUSD = s.CostUSD
			prefix[i].turn.CostUnknown = s.CostUnknown
			if sp := spanPrompt(s); sp != "" {
				prefix[i].system = sp
			}
		}
	}
	usedTool := make([]bool, len(prevTools))
	for i := range prefix {
		match := -1
		if callIDs[i] != "" {
			for j, ts := range prevTools {
				if !usedTool[j] && ts.Attrs["gen_ai.tool.call.id"] == callIDs[i] {
					match = j
					break
				}
			}
		}
		if match < 0 {
			for j, ts := range prevTools {
				if !usedTool[j] && toolName(ts) == prefix[i].turn.Call.Name {
					match = j
					break
				}
			}
		}
		if match >= 0 {
			usedTool[match] = true
			ts := prevTools[match]
			prefix[i].tool.StartMs = ts.StartMs
			prefix[i].tool.EndMs = ts.EndMs
			if prefix[i].tool.Output == "" && ts.Output != "" {
				prefix[i].tool.Output = ts.Output
			}
			if ts.Status == "error" {
				prefix[i].tool.Status = "error"
			}
		}
		prefix[i].tool.Name = cmp.Or(prefix[i].tool.Name, prefix[i].turn.Call.Name)
		prefix[i].tool.Status = cmp.Or(prefix[i].tool.Status, "ok")
	}
	return userMsg, prefix
}

// forkTools starts from receivedTools and adds any tools or parameters declared in
// gen_ai.tool.definitions so the forked model can call tools the original run didn't.
func forkTools(spans []trace.Span) []project.Tool {
	tools, _ := receivedTools(spans)
	at := map[string]int{}
	for i, t := range tools {
		at[t.Name] = i
	}
	last := ""
	for _, s := range spans {
		text := s.Attrs["gen_ai.tool.definitions"]
		if text == "" || text == last {
			continue
		}
		last = text
		var list []json.RawMessage
		_ = json.Unmarshal([]byte(text), &list)
		for _, raw := range list {
			var quoted string
			if json.Unmarshal(raw, &quoted) == nil {
				raw = json.RawMessage(quoted)
			}
			type schemaDef struct {
				Properties map[string]struct {
					Type        string `json:"type"`
					Description string `json:"description"`
				} `json:"properties"`
				Required []string `json:"required"`
			}
			type fnDef struct {
				Name        string    `json:"name"`
				Description string    `json:"description"`
				Parameters  schemaDef `json:"parameters"`
				InputSchema schemaDef `json:"inputSchema"`
			}
			var d struct {
				fnDef
				Function fnDef `json:"function"`
			}
			if json.Unmarshal(raw, &d) != nil {
				continue
			}
			name := cmp.Or(d.Name, d.Function.Name)
			if name == "" {
				continue
			}
			clean := cleanName(name)
			desc := cmp.Or(d.Description, d.Function.Description)
			sc := d.Parameters
			if len(sc.Properties) == 0 {
				sc = d.InputSchema
			}
			if len(sc.Properties) == 0 {
				sc = d.Function.Parameters
			}
			if len(sc.Properties) == 0 {
				sc = d.Function.InputSchema
			}
			idx, exists := at[clean]
			if !exists {
				idx = len(tools)
				at[clean] = idx
				tools = append(tools, project.Tool{
					Name:        clean,
					Description: cmp.Or(desc, strings.ReplaceAll(clean, "_", " ")),
					Params:      []project.Param{},
					Responses:   []project.Response{},
				})
			} else if tools[idx].Description == "" && desc != "" {
				tools[idx].Description = desc
			}
			known := map[string]int{}
			for j, p := range tools[idx].Params {
				known[p.Name] = j
			}
			for _, k := range slices.Sorted(maps.Keys(sc.Properties)) {
				prop := sc.Properties[k]
				pk := cleanName(k)
				if j, ok := known[pk]; ok {
					if tools[idx].Params[j].Description == "" && prop.Description != "" {
						tools[idx].Params[j].Description = prop.Description
					}
					continue
				}
				kind := prop.Type
				switch kind {
				case "string", "number", "integer", "boolean":
				default:
					kind = "string"
				}
				tools[idx].Params = append(tools[idx].Params, project.Param{
					Name:        pk,
					Type:        kind,
					Description: prop.Description,
					Required:    !exists && slices.Contains(sc.Required, k),
				})
			}
		}
	}
	return tools
}
