package otlp

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"tracebench/internal/trace"
)

// maxTokens keeps sums far from overflowing. No real call comes near it.
const maxTokens = 1e12

type attrs map[string]string

func (a attrs) first(keys ...string) string {
	for _, k := range keys {
		if a[k] != "" {
			return a[k]
		}
	}
	return ""
}

// fields are what the app reads from a span, whoever sent it. Each format fills in
// what the ones before it left empty.
type fields struct {
	kind          string
	input, output string
	system        string // the agent's prompt, when it isn't in the messages
	model         string
	tokensIn      int
	tokensOut     int
	failed        bool
	error         string

	tool, toolText, callID string
	definitions            string // of the tools offered to the model, as a JSON array
}

func convert(in span) trace.Span {
	a := make(attrs, len(in.attrs))
	for k, v := range in.attrs {
		a[k] = text(v)
	}
	f := fields{failed: in.failed, error: in.message}
	output := readEvents(in, a, &f)
	genAI(a, &f)
	openInference(a, &f)
	vercel(a, &f)
	openLLMetry(a, &f)
	claudeCode(in.name, output, a, &f)

	if f.kind == "" {
		switch {
		case f.tool != "":
			f.kind = trace.KindTool
		case a["gen_ai.request.model"] != "":
			f.kind = trace.KindLLM
		default:
			f.kind = trace.KindOther
		}
	}
	if f.kind == trace.KindTool {
		f.input, f.output = unquote(f.input), unquote(f.output)
	}
	s := trace.Span{
		ID: in.id, ParentID: in.parentID, Name: in.name, Kind: f.kind,
		StartMs: millis(in.start), EndMs: millis(in.end), Status: "ok",
		Input: f.input, Output: f.output, TokensIn: f.tokensIn, TokensOut: f.tokensOut, Attrs: a,
	}
	if f.failed || a["error.type"] != "" {
		s.Status = "error"
		reason := cmp.Or(f.error, a["exception.message"], a["error.type"])
		if s.Output == "" {
			s.Output = reason
		} else if in.message != "" {
			a["otel.status_description"] = in.message
		}
	}

	// The rest of the app looks these up by their OpenTelemetry names.
	for k, v := range map[string]string{
		"service.name":               in.service,
		"gen_ai.system_instructions": f.system,
		"gen_ai.request.model":       f.model,
		"gen_ai.tool.definitions":    f.definitions,
	} {
		if a[k] == "" && v != "" {
			a[k] = v
		}
	}
	if f.kind == trace.KindTool {
		for k, v := range map[string]string{"gen_ai.tool.name": f.tool, "gen_ai.tool.description": f.toolText, "gen_ai.tool.call.id": f.callID} {
			if a[k] == "" && v != "" {
				a[k] = v
			}
		}
	}
	return s
}

// message and part follow OpenTelemetry's schema for gen_ai.input.messages.
type message struct {
	Role  string `json:"role"`
	Parts []any  `json:"parts"`
}

type part struct {
	Type      string `json:"type"`
	Content   string `json:"content,omitempty"`
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments any    `json:"arguments,omitempty"`
	Response  any    `json:"response,omitempty"`
}

func (m *message) add(p part) { m.Parts = append(m.Parts, p) }

func conversation(list []message) string {
	if len(list) == 0 {
		return ""
	}
	return text(list)
}

// decoded keeps JSON as it is and quotes anything else.
func decoded(s string) any {
	if json.Valid([]byte(s)) {
		return json.RawMessage(s)
	}
	return s
}

// unquote undoes a text that was itself sent as JSON.
func unquote(s string) string {
	var inner string
	if json.Unmarshal([]byte(s), &inner) == nil {
		return inner
	}
	return s
}

func count(s string) int {
	n, err := strconv.ParseFloat(s, 64)
	if err != nil && n == 0 || n != n {
		return 0
	}
	return int(min(max(n, 0), maxTokens))
}

// readEvents moves the content that some formats put in span events to the attributes
// or fields. It returns the text of Claude Code's tool.output.
func readEvents(in span, a attrs, f *fields) (output string) {
	var input, reply []message
	for _, e := range in.events {
		body := make(attrs, len(e.attrs))
		for k, v := range e.attrs {
			body[k] = text(v)
		}
		switch e.name {
		case "exception":
			for _, k := range []string{"exception.type", "exception.message", "exception.stacktrace"} {
				if body[k] != "" {
					a[k] = body[k]
				}
			}
		case "gen_ai.client.inference.operation.details", "gen_ai.content.prompt", "gen_ai.content.completion":
			for k, v := range body {
				if a[k] == "" {
					a[k] = v
				}
			}
		case "gen_ai.system.message", "gen_ai.user.message", "gen_ai.assistant.message", "gen_ai.tool.message":
			role := strings.TrimSuffix(strings.TrimPrefix(e.name, "gen_ai."), ".message")
			input = append(input, eventMessage(role, body))
		case "gen_ai.choice":
			reply = append(reply, eventMessage("assistant", body))
		case "tool.output":
			output = body.first("output", "content", "diff")
		}
	}
	if a["gen_ai.operation.name"] != "execute_tool" {
		f.input, f.output = conversation(input), conversation(reply)
		return output
	}
	// On a tool's own span these are its arguments and its answer.
	for _, x := range []struct {
		list []message
		to   *string
	}{{input, &f.input}, {reply, &f.output}} {
		if len(x.list) > 0 && len(x.list[0].Parts) > 0 {
			p := x.list[0].Parts[0].(part)
			*x.to = cmp.Or(p.Content, text(p.Response))
		}
	}
	return output
}

// eventMessage reads the older message events, whose body arrives as attributes or as
// JSON in gen_ai.event.content.
func eventMessage(role string, body attrs) message {
	m := message{Role: role}
	var inner map[string]any
	if json.Unmarshal([]byte(body["gen_ai.event.content"]), &inner) == nil {
		body = attrs{}
		for k, v := range inner {
			body[k] = text(v)
		}
	}
	content := body["content"]
	if v := body["message"]; v != "" { // gen_ai.choice
		var choice map[string]any
		if json.Unmarshal([]byte(v), &choice) == nil {
			content = text(choice["content"])
			body["tool_calls"] = text(choice["tool_calls"])
		} else {
			content = v
		}
	}
	if content != "" {
		if role == "tool" {
			m.add(part{Type: "tool_call_response", ID: body["id"], Response: content})
		} else {
			m.add(part{Type: "text", Content: content})
		}
	}
	var calls []struct {
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments any    `json:"arguments"`
		} `json:"function"`
	}
	_ = json.Unmarshal([]byte(body["tool_calls"]), &calls)
	for _, c := range calls {
		m.add(part{Type: "tool_call", ID: c.ID, Name: c.Function.Name, Arguments: decoded(text(c.Function.Arguments))})
	}
	return m
}

// genAI reads the OpenTelemetry conventions, current and older.
// https://github.com/open-telemetry/semantic-conventions-genai
func genAI(a attrs, f *fields) {
	switch a["gen_ai.operation.name"] {
	case "chat", "text_completion", "generate_content", "realtime_inference":
		f.kind = trace.KindLLM
	case "execute_tool":
		f.kind = trace.KindTool
	case "invoke_agent", "create_agent", "invoke_workflow", "invoke_runner":
		f.kind = trace.KindAgent
	case "embeddings", "retrieval", "rerank", "agent_step": // some name a model
		f.kind = trace.KindOther
	}
	f.tool, f.toolText, f.callID = a["gen_ai.tool.name"], a["gen_ai.tool.description"], a["gen_ai.tool.call.id"]
	f.input = cmp.Or(a.first("gen_ai.input.messages", "gen_ai.tool.call.arguments", "gen_ai.prompt"), f.input)
	f.output = cmp.Or(a.first("gen_ai.output.messages", "gen_ai.tool.call.result", "gen_ai.completion"), f.output)
	f.model = a.first("gen_ai.request.model", "gen_ai.response.model")
	f.tokensIn = count(a.first("gen_ai.usage.input_tokens", "gen_ai.usage.prompt_tokens"))
	f.tokensOut = count(a.first("gen_ai.usage.output_tokens", "gen_ai.usage.completion_tokens"))
}

// openInference reads Arize's conventions, which flatten lists into the keys.
// https://github.com/Arize-ai/openinference/tree/main/spec
func openInference(a attrs, f *fields) {
	kind := strings.ToUpper(a["openinference.span.kind"])
	switch kind {
	case "":
		// input.value on its own is still worth showing.
	case "LLM":
		f.kind = cmp.Or(f.kind, trace.KindLLM)
		f.input = cmp.Or(f.input, conversation(flatMessages(a, "llm.input_messages")), flatText(a, "llm.prompts", "prompt.text", "user"))
		f.output = cmp.Or(f.output, conversation(flatMessages(a, "llm.output_messages")), flatText(a, "llm.choices", "completion.text", "assistant"))
	case "TOOL":
		f.kind = cmp.Or(f.kind, trace.KindTool)
		f.tool = cmp.Or(f.tool, a["tool.name"])
		f.toolText = cmp.Or(f.toolText, a["tool.description"])
		f.callID = cmp.Or(f.callID, a["tool.id"])
	case "AGENT":
		f.kind = cmp.Or(f.kind, trace.KindAgent)
	default:
		f.kind = cmp.Or(f.kind, trace.KindOther)
	}
	f.input = cmp.Or(f.input, a["input.value"])
	f.output = cmp.Or(f.output, a["output.value"])
	if kind == "" {
		return
	}
	f.model = cmp.Or(f.model, a.first("llm.model_name", "llm.request.model_name", "llm.response.model_name"))
	f.tokensIn = cmp.Or(f.tokensIn, count(a["llm.token_count.prompt"]))
	f.tokensOut = cmp.Or(f.tokensOut, count(a["llm.token_count.completion"]))
	var tools []any
	for _, t := range indexed(a, "llm.tools") {
		if t["tool.name"] != "" {
			tools = append(tools, map[string]string{"name": t["tool.name"], "description": t["tool.description"]})
		} else if schema := t["tool.json_schema"]; schema != "" {
			tools = append(tools, decoded(schema))
		}
	}
	if len(tools) > 0 {
		f.definitions = cmp.Or(f.definitions, text(tools))
	}
}

// vercel reads the ai.* attributes of the AI SDK up to version 6, and of version 7
// with LegacyOpenTelemetry. By default version 7 sends gen_ai.* only.
// https://github.com/vercel/ai/blob/main/packages/otel/src/legacy-open-telemetry.ts
func vercel(a attrs, f *fields) {
	op := a["ai.operationId"]
	switch {
	case op == "":
		return
	case op == "ai.toolCall":
		f.kind = trace.KindTool
		f.tool, f.callID = cmp.Or(f.tool, a["ai.toolCall.name"]), cmp.Or(f.callID, a["ai.toolCall.id"])
		f.input = cmp.Or(f.input, a["ai.toolCall.args"])
		f.output = cmp.Or(f.output, a["ai.toolCall.result"])
		return
	case strings.HasSuffix(op, ".doGenerate"), strings.HasSuffix(op, ".doStream"):
		f.kind = trace.KindLLM
	case op == "ai.generateText", op == "ai.streamText", op == "ai.generateObject", op == "ai.streamObject":
		f.kind = trace.KindAgent // repeats the tokens of the calls inside it
	default:
		f.kind = trace.KindOther
		return
	}
	f.input = cmp.Or(f.input, a["ai.prompt.messages"])
	var prompt struct{ System, Prompt, Messages any }
	if f.input == "" && json.Unmarshal([]byte(a["ai.prompt"]), &prompt) == nil {
		f.system = cmp.Or(f.system, text(prompt.System))
		switch p := cmp.Or(prompt.Messages, prompt.Prompt).(type) {
		case string:
			f.input = text([]any{map[string]any{"role": "user", "content": p}})
		case []any:
			f.input = text(p)
		}
	}
	if f.output == "" {
		m := message{Role: "assistant"}
		if t := a.first("ai.response.text", "ai.response.object"); t != "" {
			m.add(part{Type: "text", Content: t})
		}
		var calls []struct {
			ToolCallID, ToolName string
			Input, Args          any // input since version 5
		}
		_ = json.Unmarshal([]byte(a["ai.response.toolCalls"]), &calls)
		for _, c := range calls {
			args := c.Input
			if args == nil {
				args = c.Args
			}
			m.add(part{Type: "tool_call", ID: c.ToolCallID, Name: c.ToolName, Arguments: decoded(text(args))})
		}
		if len(m.Parts) > 0 {
			f.output = conversation([]message{m})
		}
	}
	f.definitions = cmp.Or(f.definitions, a["ai.prompt.tools"])
	f.model = cmp.Or(f.model, a["ai.model.id"])
	f.tokensIn = cmp.Or(f.tokensIn, count(a.first("ai.usage.inputTokens", "ai.usage.promptTokens")))
	f.tokensOut = cmp.Or(f.tokensOut, count(a.first("ai.usage.outputTokens", "ai.usage.completionTokens")))
}

// openLLMetry reads Traceloop's decorators and the indexed prompts it sent before it
// moved to gen_ai.input.messages.
// https://github.com/traceloop/openllmetry/tree/0.40.0/packages
func openLLMetry(a attrs, f *fields) {
	switch a["traceloop.span.kind"] {
	case "workflow", "agent":
		f.kind = cmp.Or(f.kind, trace.KindAgent)
	case "tool":
		f.kind = cmp.Or(f.kind, trace.KindTool)
		f.tool = cmp.Or(f.tool, a["traceloop.entity.name"])
	case "task":
		f.kind = cmp.Or(f.kind, trace.KindOther)
	}
	switch a["llm.request.type"] {
	case "chat", "completion":
		f.kind = cmp.Or(f.kind, trace.KindLLM)
	case "embedding", "rerank":
		f.kind = cmp.Or(f.kind, trace.KindOther)
	}
	if f.input == "" {
		f.input = cmp.Or(conversation(flatMessages(a, "gen_ai.prompt")), a["traceloop.entity.input"])
	}
	if f.output == "" {
		f.output = cmp.Or(conversation(flatMessages(a, "gen_ai.completion")), a["traceloop.entity.output"])
	}
	if f.definitions == "" {
		var tools []any
		for _, t := range indexed(a, "llm.request.functions") {
			tools = append(tools, map[string]string{"name": t["name"], "description": t["description"]})
		}
		if len(tools) > 0 {
			f.definitions = text(tools)
		}
	}
	if f.kind == trace.KindTool && a["traceloop.entity.input"] != "" {
		f.input, f.output = unwrapInput(f.input), unwrapOutput(f.output)
	}
}

// unwrapInput takes the arguments of a tool out of what Traceloop puts around them:
// {"args","kwargs"} in its decorators, {"input_str","inputs",…} for LangChain.
func unwrapInput(s string) string {
	var in struct {
		Args     []json.RawMessage
		Kwargs   map[string]json.RawMessage
		InputStr *string `json:"input_str"`
		Inputs   map[string]json.RawMessage
	}
	if json.Unmarshal([]byte(s), &in) != nil {
		return s
	}
	switch {
	case in.InputStr != nil && len(in.Inputs) > 0:
		return text(in.Inputs)
	case in.InputStr != nil:
		return *in.InputStr
	case in.Args == nil:
		return s
	case len(in.Args) == 0:
		return text(in.Kwargs)
	case len(in.Args) == 1 && len(in.Kwargs) == 0 && in.Args[0][0] == '{':
		return string(in.Args[0])
	}
	return text(in.Args) // values without names
}

func unwrapOutput(s string) string {
	var out map[string]json.RawMessage
	if json.Unmarshal([]byte(s), &out) == nil && len(out) == 2 && out["output"] != nil && out["kwargs"] != nil {
		return string(out["output"])
	}
	return s
}

// claudeCode reads the spans of Claude Code and the Claude Agent SDK. Most content is
// off by default, and the full prompt and conversation are never in them.
// https://code.claude.com/docs/en/monitoring-usage#traces-beta
func claudeCode(name, output string, a attrs, f *fields) {
	name, ok := strings.CutPrefix(name, "claude_code.")
	if !ok {
		return
	}
	switch name {
	case "interaction":
		f.kind = trace.KindAgent
		if p := a.first("user_prompt", "new_context"); p != "" && p != "<REDACTED>" {
			f.input = conversation([]message{{Role: "user", Parts: []any{part{Type: "text", Content: p}}}})
		}
	case "llm_request":
		f.kind = trace.KindLLM
		if c := a["new_context"]; c != "" { // mixes messages with tool results, so it isn't the user's
			f.input = conversation([]message{{Role: "context", Parts: []any{part{Type: "text", Content: c}}}})
		}
		f.output = a["response.model_output"]
		f.system, f.model = a["user_system_prompt"], cmp.Or(f.model, a["model"])
		// Unlike gen_ai.usage.input_tokens, input_tokens leaves out the cached ones.
		f.tokensIn = min(count(a["input_tokens"])+count(a["cache_read_tokens"])+count(a["cache_creation_tokens"]), maxTokens)
		f.tokensOut = count(a["output_tokens"])
	case "tool":
		f.kind = trace.KindTool
		f.tool, f.callID = a["tool_name"], cmp.Or(f.callID, a["tool_use_id"])
		f.input, f.output = a["tool_input"], cmp.Or(output, a["new_context"])
		if f.input == "" {
			args := map[string]string{}
			for key, param := range map[string]string{"full_command": "command", "file_path": "file_path", "skill_name": "skill", "subagent_type": "subagent_type"} {
				if a[key] != "" {
					args[param] = a[key]
				}
			}
			if len(args) > 0 {
				f.input = text(args)
			}
		}
	default:
		f.kind = trace.KindOther
	}
	if a["success"] == "false" {
		f.failed = true
		f.error = cmp.Or(f.error, a["error"])
	}
}

// indexed splits "prefix.0.x", "prefix.0.y", "prefix.1.x"… into one map per index.
func indexed(a attrs, prefix string) []attrs {
	items := map[int]attrs{}
	for k, v := range a {
		rest, ok := strings.CutPrefix(k, prefix+".")
		if !ok {
			continue
		}
		number, key, _ := strings.Cut(rest, ".")
		n, err := strconv.Atoi(number)
		if err != nil {
			continue
		}
		if items[n] == nil {
			items[n] = attrs{}
		}
		items[n][key] = v
	}
	out := make([]attrs, 0, len(items))
	for _, n := range slices.Sorted(maps.Keys(items)) {
		out = append(out, items[n])
	}
	return out
}

// flatMessages rebuilds the messages of OpenInference and of older OpenLLMetry, which
// differ in the names they give the same keys.
func flatMessages(a attrs, prefix string) []message {
	var out []message
	for _, in := range indexed(a, prefix) {
		m := message{Role: in.first("message.role", "role")}
		answered := in.first("message.tool_call_id", "tool_call_id")
		if content := in.first("message.content", "content"); content != "" {
			var list []struct{ Type string }
			switch {
			case answered != "" || m.Role == "tool":
				m.add(part{Type: "tool_call_response", ID: answered, Response: content})
			case json.Unmarshal([]byte(content), &list) == nil && len(list) > 0 && list[0].Type != "":
				var parts []any
				_ = json.Unmarshal([]byte(content), &parts)
				m.Parts = append(m.Parts, parts...)
			default:
				m.add(part{Type: "text", Content: content})
			}
		}
		contents := indexed(in, "message.contents")
		if len(m.Parts) == 0 {
			for _, c := range contents {
				if c["message_content.text"] == "" {
					continue
				}
				if answered != "" || m.Role == "tool" {
					m.add(part{Type: "tool_call_response", ID: answered, Response: c["message_content.text"]})
				} else {
					m.add(part{Type: cmp.Or(c["message_content.type"], "text"), Content: c["message_content.text"]})
				}
			}
		}
		calls := append(indexed(in, "message.tool_calls"), indexed(in, "tool_calls")...)
		if len(calls) == 0 {
			calls = contents
		}
		for _, c := range calls {
			if name := c.first("tool_call.function.name", "name"); name != "" {
				m.add(part{Type: "tool_call", ID: c.first("tool_call.id", "id"), Name: name,
					Arguments: decoded(c.first("tool_call.function.arguments", "arguments"))})
			}
		}
		if m.Role != "" || len(m.Parts) > 0 {
			out = append(out, m)
		}
	}
	return out
}

// flatText rebuilds the prompts or answers of the older completions APIs.
func flatText(a attrs, prefix, key, role string) string {
	var out []message
	for _, in := range indexed(a, prefix) {
		out = append(out, message{Role: role, Parts: []any{part{Type: "text", Content: in[key]}}})
	}
	return conversation(out)
}
