package otlp_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"tracebench/internal/agent"
	"tracebench/internal/otlp"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

// receive decodes an export and passes it through a database, as the server does.
func receive(t *testing.T, body []byte, protobuf bool) []*trace.Trace {
	t.Helper()
	export, err := otlp.Decode(body, protobuf)
	if err != nil || export.Rejected > 0 {
		t.Fatalf("rejected %d (%s), %v", export.Rejected, export.Reason, err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Ingest(t.Context(), export.Traces, store.Limits{}); err != nil {
		t.Fatal(err)
	}
	var out []*trace.Trace
	for _, in := range export.Traces {
		got, err := db.Trace(t.Context(), in.ID)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, got)
	}
	return out
}

func kinds(tr *trace.Trace) string {
	var out []string
	for _, s := range tr.Spans {
		kind := s.Kind
		if s.Status == "error" {
			kind += "!"
		}
		out = append(out, kind)
	}
	return strings.Join(out, " ")
}

func tools(d agent.Draft) string {
	var out []string
	for _, tool := range d.Tools {
		for _, r := range tool.Responses {
			when, _ := json.Marshal(r.When)
			out = append(out, fmt.Sprintf("%s (%s) %s = %s error=%v", tool.Name, tool.Description, when, strings.ReplaceAll(r.Result, " ", ""), r.Error))
		}
	}
	return strings.Join(out, "; ")
}

const (
	question = "Will it rain in Lima?"
	prompt   = "You are a weather assistant."
	answer   = "Probably not: 5% chance of rain in Lima."
	noText   = "The trace doesn't include the message. Many SDKs leave it out unless you turn on content capture."
	noPrompt = "The trace doesn't include the agent's prompt."
	gaps     = "Some tool calls came without their arguments or their answer. Complete them in the project's tools."
)

// The files are exports of real SDKs against a fake model, all of the same run: a
// question, one get_forecast call and a reply. Only their resource attributes and local
// paths were removed. "Bare" runs have no span around the model calls, so each call is
// its own trace. The one called handmade was written from the documentation.
func TestCaptures(t *testing.T) {
	type summary struct{ kinds, message, prompt, tools, reply, tokens, notes string }
	forecast := `get_forecast (Rain chance) {"city":"Lima"} = {"city":"Lima","rain_chance":5} error=false`
	undescribed := strings.Replace(forecast, "Rain chance", "get forecast", 1)
	timeout := `get_forecast (Rain chance) {"city":"Lima"} = upstreamtimedout error=true`
	unanswered := `get_forecast (Rain chance) {"city":"Lima"} =  error=false`
	whole := summary{"agent llm tool llm", question, prompt, forecast, answer, "130/21", ""}
	plain := whole
	plain.tools = undescribed
	bare1 := summary{"llm", question, prompt, unanswered, "", "50/9", gaps}
	bare2 := summary{"llm", question, prompt, forecast, answer, "80/12", ""}
	silent1 := summary{"llm", "", "", "", "", "50/9", noText + noPrompt}
	silent2 := summary{"llm", "", "", "", "", "80/12", noText + noPrompt}
	silent := summary{"agent llm tool llm", "", "", undescribed, "", "130/21", noText + noPrompt}
	steps := whole
	steps.kinds = "agent other llm tool other llm"
	stepsFailed := steps
	stepsFailed.kinds, stepsFailed.tools = "agent other llm tool! other llm", timeout
	failed := whole
	failed.kinds, failed.tools = "agent llm tool! llm", timeout

	for file, want := range map[string][]summary{
		"js-openinference-openai-json-bare.json":    {bare1, bare2},
		"js-openinference-openai-json-rooted.json":  {whole},
		"js-openinference-openai-protobuf.pb":       {whole},
		"js-openllmetry-anthropic-json-rooted.json": {plain},
		"js-otel-openai-json-content-rooted.json":   {plain},
		"js-otel-openai-json-nocontent-bare.json":   {silent1, silent2},
		"js-otel-openai-protobuf-default.pb":        {silent1, silent2},
		"js-vercel-ai6-json.json":                   {whole},
		"js-vercel-ai6-toolerror-json.json":         {failed},
		"js-vercel-ai7-json.json":                   {steps},
		"js-vercel-ai7-protobuf.pb":                 {steps},
		"js-vercel-ai7-toolerror-json.json":         {stepsFailed},
		"py-openinference-openai-json-rooted.json":  {whole},
		"py-openinference-openai-protobuf.pb":       {whole},
		"py-openllmetry-openai-json-bare.json":      {bare1, bare2},
		"py-openllmetry-openai-json-rooted.json":    {whole},
		"py-openllmetry-openai-protobuf.pb":         {whole},
		"py-otel-openai-json-content-rooted.json":   {plain},
		"py-otel-openai-json-nocontent-bare.json":   {silent1, silent2},
		"py-otel-openai-readme-env.pb":              {silent},
		"handmade-structured-anyvalue-and-openinference-tool.json": {{"llm tool", "Will it rain?", "",
			`get_forecast (get forecast) {"city":"Lima"} = 5 error=false`, "", "0/0", noPrompt}},
	} {
		t.Run(file, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join("testdata", file))
			if err != nil {
				t.Fatal(err)
			}
			got := receive(t, body, filepath.Ext(file) == ".pb")
			if len(got) != len(want) {
				t.Fatalf("got %d traces", len(got))
			}
			for i, tr := range got {
				d := agent.FromTrace(tr)
				check := agent.EvaluateReceived(project.Setup{Case: project.Case{Checks: []project.Check{{Kind: project.ReplyContains, Text: answer}}}}, tr)[0]
				g := summary{kinds(tr), d.Message, d.Prompt, tools(d), "", fmt.Sprintf("%d/%d", tr.TokensIn, tr.TokensOut), strings.Join(d.Notes, "")}
				if check.Pass {
					g.reply = answer
				}
				if g != want[i] {
					t.Errorf("trace %d\n got %+v\nwant %+v", i, g, want[i])
				}
				for _, s := range tr.Spans {
					if s.Attrs["service.name"] == "" && !strings.HasPrefix(file, "handmade") {
						t.Errorf("%s lost its service name", s.Name)
					}
					if s.Kind == trace.KindLLM && !strings.HasPrefix(file, "handmade") && s.Attrs["gen_ai.request.model"] == "" {
						t.Errorf("%s lost its model", s.Name)
					}
				}
			}
		})
	}
}

func TestExceptionsStayVisible(t *testing.T) {
	for _, file := range []string{"js-vercel-ai6-toolerror-json.json", "js-vercel-ai7-toolerror-json.json"} {
		body, _ := os.ReadFile(filepath.Join("testdata", file))
		tr := receive(t, body, false)[0]
		i := slices.IndexFunc(tr.Spans, func(s trace.Span) bool { return s.Kind == trace.KindTool })
		if a := tr.Spans[i].Attrs; a["exception.message"] != "upstream timed out" || !strings.Contains(a["exception.stacktrace"], "at ") {
			t.Errorf("%s: got %v", file, a)
		}
	}
}

// sp writes a span the short way: attributes as a map, times in ms.
type sp struct {
	id, parent, name string
	start, end       int
	attrs            map[string]any
	events           map[string]map[string]any
	status           int
}

func export(spans ...sp) []byte {
	keyValues := func(m map[string]any) []any {
		out := []any{}
		for k, v := range m {
			key := "stringValue"
			switch v.(type) {
			case int:
				key = "intValue"
			case bool:
				key = "boolValue"
			case float64:
				key = "doubleValue"
			}
			out = append(out, map[string]any{"key": k, "value": map[string]any{key: v}})
		}
		return out
	}
	list := []any{}
	for _, s := range spans {
		events := []any{}
		for _, name := range slices.Sorted(maps.Keys(s.events)) {
			events = append(events, map[string]any{"name": name, "attributes": keyValues(s.events[name])})
		}
		list = append(list, map[string]any{"traceId": "ab", "spanId": s.id, "parentSpanId": s.parent, "name": s.name,
			"startTimeUnixNano": fmt.Sprint(1_700_000_000_000_000_000 + s.start*1_000_000), "endTimeUnixNano": fmt.Sprint(1_700_000_000_000_000_000 + s.end*1_000_000),
			"attributes": keyValues(s.attrs), "events": events, "status": map[string]any{"code": s.status}})
	}
	b, _ := json.Marshal(map[string]any{"resourceSpans": []any{map[string]any{"scopeSpans": []any{map[string]any{"spans": list}}}}})
	return b
}

// These follow the documentation or source of each project: there was no capture.
func TestDocumentedFormats(t *testing.T) {
	forecast := `get_forecast (get forecast) {"city":"Lima"} = rainy error=false`
	described := strings.Replace(forecast, "get forecast", "Rain chance", 1)
	for name, c := range map[string]struct {
		spans                                []sp
		kinds, message, prompt, tools, notes string
		tokens                               string
	}{
		"OpenLLMetry 0.40": {[]sp{
			{id: "1", name: "weather.workflow", end: 90, attrs: map[string]any{"traceloop.span.kind": "workflow", "traceloop.entity.input": `{"args":[],"kwargs":{"city":"Lima"}}`}},
			{id: "2", parent: "1", name: "openai.chat", start: 1, end: 10, attrs: map[string]any{"llm.request.type": "chat", "gen_ai.system": "OpenAI", "gen_ai.request.model": "m",
				"gen_ai.prompt.0.role": "system", "gen_ai.prompt.0.content": prompt, "gen_ai.prompt.1.role": "user", "gen_ai.prompt.1.content": `[{"type":"text","text":"Will it rain in Lima?"}]`,
				"llm.request.functions.0.name": "get_forecast", "llm.request.functions.0.description": "Rain chance",
				"gen_ai.completion.0.role": "assistant", "gen_ai.completion.0.tool_calls.0.id": "c1", "gen_ai.completion.0.tool_calls.0.name": "get_forecast", "gen_ai.completion.0.tool_calls.0.arguments": `{"city":"Lima"}`,
				"gen_ai.usage.prompt_tokens": 50, "gen_ai.usage.completion_tokens": 9}},
			{id: "3", parent: "1", name: "get_forecast.tool", start: 11, end: 20, attrs: map[string]any{"traceloop.span.kind": "tool", "traceloop.entity.name": "get_forecast",
				"traceloop.entity.input": `{"args":["Lima"],"kwargs":{}}`, "traceloop.entity.output": `"rainy"`}},
		}, "agent llm tool", question, prompt, described, "", "50/9"},
		"OpenLLMetry for LangChain": {[]sp{
			{id: "1", name: "get_forecast.tool", end: 9, attrs: map[string]any{"traceloop.span.kind": "tool", "traceloop.entity.name": "get_forecast",
				"traceloop.entity.input":     `{"input_str":"{'city': 'Lima'}","tags":[],"metadata":{},"inputs":{"city":"Lima"},"kwargs":{}}`,
				"gen_ai.tool.call.arguments": `{"input_str":"{'city': 'Lima'}","tags":[],"metadata":{},"inputs":{"city":"Lima"},"kwargs":{}}`,
				"traceloop.entity.output":    `{"output":"rainy","kwargs":{}}`}},
		}, "tool", "", "", forecast, noText + noPrompt, "0/0"},
		"message events": {[]sp{
			{id: "1", name: "chat m", end: 9, attrs: map[string]any{"gen_ai.operation.name": "chat"}, events: map[string]map[string]any{
				"gen_ai.system.message": {"gen_ai.event.content": `{"role":"system","content":"You are a weather assistant."}`},
				"gen_ai.user.message":   {"content": question},
				"gen_ai.choice":         {"gen_ai.event.content": `{"index":0,"message":{"tool_calls":[{"id":"c1","type":"function","function":{"name":"get_forecast","arguments":"{\"city\":\"Lima\"}"}}]}}`},
			}},
			{id: "2", name: "execute_tool get_forecast", start: 10, end: 19, attrs: map[string]any{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "get_forecast"}, events: map[string]map[string]any{
				"gen_ai.tool.message": {"role": "tool", "content": `{"city":"Lima"}`, "id": "c1"}, "gen_ai.choice": {"message": "rainy", "id": "c1"}}},
		}, "llm tool", question, prompt, forecast, "", "0/0"},
		"operation details event": {[]sp{
			{id: "1", name: "chat m", end: 9, attrs: map[string]any{"gen_ai.operation.name": "chat"}, events: map[string]map[string]any{
				"gen_ai.client.inference.operation.details": {"gen_ai.system_instructions": `[{"type":"text","content":"You are a weather assistant."}]`,
					"gen_ai.input.messages": `[{"role":"user","parts":[{"type":"text","content":"Will it rain in Lima?"}]}]`}}},
		}, "llm", question, prompt, "", "", "0/0"},
		"AI SDK 4 streaming": {[]sp{
			{id: "1", name: "ai.streamText", end: 90, attrs: map[string]any{"ai.operationId": "ai.streamText", "ai.prompt": `{"system":"You are a weather assistant.","messages":[{"role":"user","content":"Will it rain in Lima?"}]}`, "ai.usage.promptTokens": 50}},
			{id: "2", parent: "1", name: "ai.streamText.doStream", start: 1, end: 9, attrs: map[string]any{"ai.operationId": "ai.streamText.doStream", "ai.usage.promptTokens": 50, "ai.usage.completionTokens": 9,
				"ai.response.toolCalls": `[{"toolCallType":"function","toolCallId":"c1","toolName":"get_forecast","args":"{\"city\":\"Lima\"}"}]`}},
			{id: "3", parent: "1", name: "ai.toolCall", start: 10, end: 19, attrs: map[string]any{"ai.operationId": "ai.toolCall", "ai.toolCall.name": "get_forecast", "ai.toolCall.id": "c1", "ai.toolCall.args": `{"city":"Lima"}`, "ai.toolCall.result": `"rainy"`}},
		}, "agent llm tool", question, prompt, forecast, "", "50/9"},
		// LangChain sends a tool's input as Python text, but the model's call has it as JSON.
		"OpenInference for LangChain": {[]sp{
			{id: "1", name: "LangGraph", end: 90, attrs: map[string]any{"openinference.span.kind": "CHAIN", "input.value": `{"messages":[["user","something else"]]}`}},
			{id: "2", parent: "1", name: "ChatOpenAI", start: 1, end: 9, attrs: map[string]any{"openinference.span.kind": "LLM", "llm.token_count.prompt": 50, "llm.token_count.completion": 9,
				"llm.input_messages.0.message.role": "system", "llm.input_messages.0.message.content": prompt,
				"llm.input_messages.1.message.role": "user", "llm.input_messages.1.message.contents.0.message_content.type": "text", "llm.input_messages.1.message.contents.0.message_content.text": question,
				"llm.output_messages.0.message.role":                                    "assistant",
				"llm.output_messages.0.message.contents.0.message_content.type":         "tool_use",
				"llm.output_messages.0.message.contents.0.tool_call.function.name":      "get_forecast",
				"llm.output_messages.0.message.contents.0.tool_call.function.arguments": `{"city":"Lima"}`}},
			{id: "3", parent: "1", name: "get_forecast", start: 10, end: 19, attrs: map[string]any{"openinference.span.kind": "TOOL", "tool.name": "get_forecast", "tool.description": "Rain chance", "input.value": "{'city': 'Lima'}", "output.value": "rainy"}},
		}, "other llm tool", question, prompt, described, "", "50/9"},
		"Claude Code with content": {[]sp{
			{id: "1", name: "claude_code.interaction", end: 90, attrs: map[string]any{"span.type": "interaction", "user_prompt": "List the files"}},
			{id: "2", parent: "1", name: "claude_code.llm_request", start: 1, end: 9, attrs: map[string]any{"model": "claude-x", "gen_ai.request.model": "claude-x", "input_tokens": 10, "cache_read_tokens": 40, "output_tokens": 9, "success": true, "new_context": "not the message"}},
			{id: "3", parent: "1", name: "claude_code.tool", start: 10, end: 30, attrs: map[string]any{"tool_name": "Bash", "full_command": "ls"}, events: map[string]map[string]any{"tool.output": {"output": "a.txt"}}},
			{id: "4", parent: "3", name: "claude_code.tool.execution", start: 11, end: 30, attrs: map[string]any{"success": true}},
			{id: "5", parent: "1", name: "claude_code.tool", start: 40, end: 50, attrs: map[string]any{"tool_name": "Read", "file_path": "b.txt"}},
			{id: "6", parent: "5", name: "claude_code.tool.execution", start: 41, end: 50, status: 2, attrs: map[string]any{"success": false, "error": "Error:ENOENT"}},
		}, "agent llm tool other tool other!", "List the files", "", `Bash (Bash) {"command":"ls"} = a.txt error=false; Read (Read) {"file_path":"b.txt"} = Error:ENOENT error=true`, noPrompt, "50/9"},
		"Claude Code by default": {[]sp{
			{id: "1", name: "claude_code.interaction", end: 90, attrs: map[string]any{"user_prompt": "<REDACTED>"}},
			{id: "2", parent: "1", name: "claude_code.tool", start: 10, end: 30, attrs: map[string]any{"tool_name": "Bash"}},
		}, "agent tool", "", "", `Bash (Bash) {} =  error=false`, "Claude Code left the message out. Set OTEL_LOG_USER_PROMPTS=1 to include it." + noPrompt + gaps, "0/0"},
		"unknown content is not the message": {[]sp{
			{id: "1", name: "run", end: 90, attrs: map[string]any{"input.value": "not from the user"}},
			{id: "2", parent: "1", name: "chat", start: 1, end: 9, attrs: map[string]any{"gen_ai.operation.name": "chat", "gen_ai.input.messages": `{"q":"x"}`}},
		}, "other llm", "", "", "", "The message isn't in a format TraceBench can read. Look for it in the steps and copy it here." + noPrompt, "0/0"},
	} {
		t.Run(name, func(t *testing.T) {
			tr := receive(t, export(c.spans...), false)[0]
			d := agent.FromTrace(tr)
			for _, x := range [][2]string{{kinds(tr), c.kinds}, {d.Message, c.message}, {d.Prompt, c.prompt}, {tools(d), c.tools},
				{strings.Join(d.Notes, ""), c.notes}, {fmt.Sprintf("%d/%d", tr.TokensIn, tr.TokensOut), c.tokens}} {
				if x[0] != x[1] {
					t.Errorf("\n got %s\nwant %s", x[0], x[1])
				}
			}
		})
	}
}

// Millisecond clocks make a tool and the model call after it start together.
func TestOrderOnTies(t *testing.T) {
	tr := receive(t, export(
		sp{id: "a4", parent: "a1", name: "reply", start: 5, end: 9},
		sp{id: "b3", parent: "a1", name: "tool", start: 5, end: 5},
		sp{id: "a2", parent: "a1", name: "ask", start: 0, end: 5},
		sp{id: "c1", parent: "c2", name: "loop", start: 9, end: 9},
		sp{id: "c2", parent: "c1", name: "loop", start: 9, end: 9},
		sp{id: "a1", name: "agent", start: 0, end: 9},
	), false)[0]
	var got []string
	for _, s := range tr.Spans {
		got = append(got, s.Name)
	}
	if strings.Join(got, " ") != "agent ask tool reply loop loop" {
		t.Errorf("got %v", got)
	}
}

func TestBadSpansStayAlone(t *testing.T) {
	const good = `{"traceId":"AB","spanId":"1","parentSpanId":"0000000000000000","startTimeUnixNano":"5000000","name":"good"}`
	body := []byte(`{"resourceSpans":[{"scopeSpans":[{"spans":[` + good + `,{"traceId":"ab","startTimeUnixNano":"1"},{"traceId":"ab","spanId":"2"},
		{"traceId":"ab","spanId":"3","startTimeUnixNano":"soon"},{"traceId":"ab","spanId":"4","startTimeUnixNano":"1","name":7}]}]}]}`)
	got, err := otlp.Decode(body, false)
	if err != nil || got.Rejected != 4 || len(got.Traces) != 1 || len(got.Traces[0].Spans) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if s := got.Traces[0].Spans[0]; s.StartMs != 5 || s.EndMs != 5 || s.ParentID != "" {
		t.Errorf("got %+v", s)
	}
	if r := string(got.Response(false)); r != `{"partialSuccess":{"errorMessage":"every span needs a traceId and a spanId","rejectedSpans":"4"}}` {
		t.Errorf("got %s", r)
	}

	pb, _ := proto.Marshal(&tracepb.Span{TraceId: []byte{0xab}, SpanId: []byte{1}, Name: "good", EndTimeUnixNano: 7_000_000})
	bad := []byte{0x2a, 1, 0xff} // a name that isn't UTF-8
	list := append(append([]byte{0x12, byte(len(pb))}, pb...), append([]byte{0x12, byte(len(bad))}, bad...)...)
	list = append([]byte{0x12, byte(len(list))}, list...)
	got, err = otlp.Decode(append([]byte{0x0a, byte(len(list))}, list...), true)
	if err != nil || got.Rejected != 1 || len(got.Traces) != 1 || got.Traces[0].Spans[0].StartMs != 7 {
		t.Fatalf("got %+v, %v", got, err)
	}

	for body, protobuf := range map[string]bool{`{`: false, `[]`: false, "\x0a\x05x": true, `{"resourceSpans":[{"scopeSpans":[{"spans":[{}]}]}]}`: false} {
		if _, err := otlp.Decode([]byte(body), protobuf); err == nil {
			t.Errorf("%q was accepted", body)
		}
	}
}

func TestRepeatedSpansAndTokens(t *testing.T) {
	llm := func(id string, tokens any) sp {
		return sp{id: id, name: "chat", end: 1, attrs: map[string]any{"gen_ai.operation.name": "chat", "gen_ai.usage.input_tokens": tokens}}
	}
	if tr := receive(t, export(llm("1", 100), llm("1", 100)), false)[0]; tr.SpanCount != 1 || tr.TokensIn != 100 {
		t.Errorf("got %d spans, %d tokens", tr.SpanCount, tr.TokensIn)
	}
	for in, want := range map[any]int{-5: 0, 12.0: 12, "NaN": 0, "many": 0, "99999999999999999999": 1e12, "1e999": 1e12} {
		if tr := receive(t, export(llm("1", in)), false)[0]; tr.TokensIn != want {
			t.Errorf("%v: got %d", in, tr.TokensIn)
		}
	}
	if tr := receive(t, export(llm("1", "9e30"), llm("2", "9e30")), false)[0]; tr.TokensIn != 2e12 {
		t.Errorf("got %d", tr.TokensIn)
	}
}

func TestEveryKindOfValue(t *testing.T) {
	str := func(s string) *commonpb.AnyValue {
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}}
	}
	list := &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: &commonpb.ArrayValue{Values: []*commonpb.AnyValue{str("a<b"),
		{Value: &commonpb.AnyValue_IntValue{IntValue: math.MaxInt64}}, {Value: &commonpb.AnyValue_DoubleValue{DoubleValue: math.NaN()}},
		{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}, {Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte("hi")}}, {},
		{Value: &commonpb.AnyValue_KvlistValue{KvlistValue: &commonpb.KeyValueList{Values: []*commonpb.KeyValue{{Key: "k", Value: str("v")}}}}}}}}}
	pb, err := proto.Marshal(&tracepb.TracesData{ResourceSpans: []*tracepb.ResourceSpans{{ScopeSpans: []*tracepb.ScopeSpans{{Spans: []*tracepb.Span{{
		TraceId: []byte{0xab}, SpanId: []byte{1}, StartTimeUnixNano: 1, Attributes: []*commonpb.KeyValue{{Key: "x", Value: list}}}}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	js := `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"ab","spanId":"01","startTimeUnixNano":1,"attributes":[{"key":"x","value":{"arrayValue":{"values":[
		{"stringValue":"a<b"},{"intValue":"9223372036854775807"},{"doubleValue":"NaN"},{"boolValue":true},{"bytesValue":"aGk="},{},{"kvlistValue":{"values":[{"key":"k","value":{"stringValue":"v"}}]}}]}}}]}]}]}]}`
	for body, protobuf := range map[string]bool{string(pb): true, js: false} {
		got, err := otlp.Decode([]byte(body), protobuf)
		if err != nil {
			t.Fatal(err)
		}
		if x := got.Traces[0].Spans[0].Attrs["x"]; x != `["a<b",9223372036854775807,"NaN",true,"aGk=",null,{"k":"v"}]` {
			t.Errorf("protobuf %v: got %s", protobuf, x)
		}
	}
}

// 8 MB of empty spans is a few KB with gzip. It used to allocate over 2 GB.
func TestManySpans(t *testing.T) {
	empty := `{"resourceSpans":[{"scopeSpans":[{"spans":[` + strings.Repeat(`{},`, 2_700_000) + `{}]}]}]}`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := otlp.Decode([]byte(empty), false); err == nil {
		t.Error("empty spans were accepted")
	}
	runtime.ReadMemStats(&after)
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 1200 {
		t.Errorf("allocated %d MB in total", mb)
	}
	var spans []sp
	for i := range 10_001 {
		spans = append(spans, sp{id: fmt.Sprintf("%x", i+1), name: "x"})
	}
	if got, err := otlp.Decode(export(spans...), false); err != nil || got.Rejected != 1 || len(got.Traces[0].Spans) != 10_000 {
		t.Errorf("rejected %d, %v", got.Rejected, err)
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.*")
	for _, name := range files {
		body, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(body, filepath.Ext(name) == ".pb")
	}
	f.Fuzz(func(t *testing.T, body []byte, protobuf bool) {
		got, err := otlp.Decode(body, protobuf)
		if err != nil {
			return
		}
		for _, tr := range got.Traces {
			tr.Summarize()
			if tr.TokensIn < 0 || tr.TokensOut < 0 || tr.DurationMs < 0 {
				t.Errorf("got %+v", tr)
			}
			agent.FromTrace(tr)
			agent.EvaluateReceived(project.Setup{}, tr)
		}
		got.Response(protobuf)
	})
}
