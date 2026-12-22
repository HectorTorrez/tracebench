package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tracebench/internal/otlp"
	"tracebench/internal/project"
	"tracebench/internal/trace"
)

func responses(t project.Tool) string {
	var out []string
	for _, r := range t.Responses {
		out = append(out, r.Result)
	}
	return strings.Join(out, " ")
}

func TestMergedResponsesKeepTheirOrder(t *testing.T) {
	r := func(result string, when ...string) project.Response {
		m := map[string]string{}
		for _, k := range when {
			m[k] = "1"
		}
		return project.Response{When: m, Result: result}
	}
	p := project.Project{Tools: []project.Tool{{Name: "t", Params: []project.Param{{Name: "a"}},
		Responses: []project.Response{r("old-any"), r("old-ab", "a", "b"), r("old-a", "a")}}}}
	AddTools(&p, []project.Tool{{Name: "t", Params: []project.Param{{Name: "a"}, {Name: "c", Required: true}},
		Responses: []project.Response{r("a", "a"), r("c", "c"), r("abc", "a", "b", "c"), r("c-again", "c")}}, {Name: "new"}})
	if got := responses(p.Tools[0]); got != "abc c old-any old-ab old-a" {
		t.Errorf("got %s", got)
	}
	if len(p.Tools) != 2 || len(p.Tools[0].Params) != 2 || p.Tools[0].Params[1].Required {
		t.Errorf("got %+v", p.Tools)
	}
}

// It took 5 s for 16,000 calls when every answer was compared with the others.
func TestManyDifferentCalls(t *testing.T) {
	tr := &trace.Trace{}
	for i := range 40_000 {
		tr.Spans = append(tr.Spans, trace.Span{ID: fmt.Sprint(i), Kind: trace.KindTool, Name: "find", Status: "ok",
			Input: fmt.Sprintf(`{"n":%d}`, i), Output: "x"})
	}
	start := time.Now()
	d := FromTrace(tr)
	AddTools(&project.Project{Tools: d.Tools}, d.Tools)
	if n := len(d.Tools[0].Responses); n != 40_000 {
		t.Errorf("got %d responses", n)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %s", took)
	}
}

// Some servers give the first call of every turn the same id.
func TestReusedCallIDs(t *testing.T) {
	asks := func(city string) string {
		return `{"role":"assistant","tool_calls":[{"id":"0","function":{"name":"f","arguments":"{\"city\":\"` + city + `\"}"}}]}`
	}
	says := func(text string) string { return `{"role":"tool","tool_call_id":"0","content":"` + text + `"}` }
	spans := []trace.Span{
		{ID: "1", Kind: trace.KindLLM, Input: `[{"role":"user","content":"hi"}]`, Output: asks("Lima")},
		{ID: "2", Kind: trace.KindLLM, Input: "[" + asks("Lima") + "," + says("dry") + "]", Output: asks("Quito")},
		{ID: "3", Kind: trace.KindLLM, Input: "[" + strings.Join([]string{asks("Lima"), says("dry"), asks("Quito"), says("wet")}, ",") + "]", Output: `{"role":"assistant","content":"done"}`},
	}
	tr := &trace.Trace{Spans: spans}
	if d := FromTrace(tr); len(d.Tools) != 1 || responses(d.Tools[0]) != "dry wet" || d.Tools[0].Responses[1].When["city"] != "Quito" {
		t.Errorf("got %+v", d)
	}
	// The checks see those calls too, though the trace has no spans for the tools.
	got := EvaluateReceived(project.Setup{Case: project.Case{Checks: []project.Check{
		{Kind: project.Called, Tool: "f", Args: map[string]string{"city": "Quito"}}, {Kind: project.ReplyContains, Text: "done"}}}}, tr)
	if !got[0].Pass || !got[1].Pass {
		t.Errorf("got %+v", got)
	}
}

type captureModel struct {
	steps []step
	n     int
	seen  [][]Message
	tools [][]project.Tool
}

func (*captureModel) Name() string    { return "capture-1" }
func (*captureModel) Simulated() bool { return false }
func (m *captureModel) Next(_ context.Context, setup project.Setup, msgs []Message) (Turn, error) {
	cp := make([]Message, len(msgs))
	copy(cp, msgs)
	m.seen = append(m.seen, cp)
	m.tools = append(m.tools, setup.Tools)
	st := m.steps[min(m.n, len(m.steps)-1)]
	m.n++
	return st.turn, st.err
}

func loadOTLP(t *testing.T, name string) []*trace.Trace {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "otlp", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	exp, err := otlp.Decode(data, strings.HasSuffix(name, ".pb"))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return exp.Traces
}

func TestForkReceivedOTLPTestdata(t *testing.T) {
	files := []string{
		"js-openinference-openai-json-rooted.json",
		"js-openinference-openai-protobuf.pb",
		"js-openllmetry-anthropic-json-rooted.json",
		"js-otel-openai-json-content-rooted.json",
		"js-vercel-ai6-json.json",
		"js-vercel-ai7-json.json",
		"js-vercel-ai7-protobuf.pb",
		"py-openinference-openai-protobuf.pb",
		"py-openllmetry-openai-protobuf.pb",
		"py-otel-openai-json-content-rooted.json",
	}
	for _, file := range files {
		t.Run(file, func(t *testing.T) {
			traces := loadOTLP(t, file)
			parent := traces[0]
			llms := modelSpans(parent)
			if len(llms) < 2 {
				t.Fatalf("want at least 2 LLM spans, got %d", len(llms))
			}

			// 1. Fork from start (empty spanID defaults to first LLM span) and call the mock tool.
			m := &captureModel{steps: []step{
				calls("get_forecast", map[string]any{"city": "Lima"}),
				says("Dry in Lima (5%)."),
			}}
			f, err := Fork(t.Context(), m, parent, "", "Be brief.")
			if err != nil {
				t.Fatalf("fork from start: %v", err)
			}
			if f.Source != trace.SourceDemo || f.ForkedFrom != parent.ID || f.ForkSpan != llms[0].ID || f.ProjectID != "" {
				t.Fatalf("unexpected fork metadata: %+v", f)
			}
			if len(m.seen) != 2 || m.seen[0][0].Content != "Be brief." || m.seen[0][1].Content != "Will it rain in Lima?" {
				t.Fatalf("unexpected first turn msgs: %+v", m.seen)
			}
			// Second turn should see the mock tool response from the original trace.
			if got := m.seen[1][len(m.seen[1])-1]; got.Role != "tool" || !strings.Contains(got.Content, "rain_chance") {
				t.Fatalf("expected mock tool response, got %+v", got)
			}
			for _, s := range f.Spans {
				if s.Inherited {
					t.Errorf("fork from start should have no inherited spans: %+v", s)
				}
			}

			// 2. Fork mid-conversation (second LLM span).
			m2 := &captureModel{steps: []step{says("Sunny!")}}
			f2, err := Fork(t.Context(), m2, parent, llms[1].ID, "Be optimistic.")
			if err != nil {
				t.Fatalf("mid-conversation fork: %v", err)
			}
			if f2.ForkSpan != llms[1].ID {
				t.Fatalf("got forkSpan %q, want %q", f2.ForkSpan, llms[1].ID)
			}
			if len(m2.seen) != 1 || len(m2.seen[0]) != 4 {
				t.Fatalf("expected 4 msgs (system, user, assistant, tool), got %+v", m2.seen)
			}
			if m2.seen[0][0].Content != "Be optimistic." || m2.seen[0][1].Content != "Will it rain in Lima?" || m2.seen[0][2].Role != "assistant" || m2.seen[0][3].Role != "tool" {
				t.Fatalf("unexpected mid-fork msgs: %+v", m2.seen[0])
			}
			f2LLMs := modelSpans(f2)
			if len(f2LLMs) != 2 || !f2LLMs[0].Inherited || f2LLMs[1].Inherited {
				t.Fatalf("expected 1 inherited + 1 new LLM span, got %+v", f2LLMs)
			}

			// 3. Re-fork the forked trace from its continuation step.
			m3 := &captureModel{steps: []step{says("Even sunnier!")}}
			f3, err := Fork(t.Context(), m3, f2, f2LLMs[1].ID, "Be very optimistic.")
			if err != nil {
				t.Fatalf("re-fork: %v", err)
			}
			if f3.ForkedFrom != f2.ID || f3.Spans[0].Output != "Even sunnier!" {
				t.Fatalf("unexpected re-fork: %+v", f3)
			}
		})
	}
}

func TestForkReceivedBareAndToolError(t *testing.T) {
	// Bare trace 2 has prior assistant+tool messages only in Input (no earlier LLM span).
	bare := loadOTLP(t, "js-openinference-openai-json-bare.json")
	if len(bare) < 2 {
		t.Fatalf("want 2 traces, got %d", len(bare))
	}
	m := &captureModel{steps: []step{says("No rain.")}}
	f, err := Fork(t.Context(), m, bare[1], "", "Be concise.")
	if err != nil {
		t.Fatalf("bare fork: %v", err)
	}
	if len(m.seen) != 1 || len(m.seen[0]) != 4 || m.seen[0][3].Role != "tool" {
		t.Fatalf("expected reconstructed prefix in bare trace, got %+v", m.seen)
	}
	if llms := modelSpans(f); len(llms) != 2 || !llms[0].Inherited || llms[1].Inherited {
		t.Fatalf("expected 1 inherited + 1 new LLM span, got %+v", llms)
	}

	// Tool-error traces preserve the failed status on the inherited tool span.
	for _, file := range []string{"js-vercel-ai6-toolerror-json.json", "js-vercel-ai7-toolerror-json.json"} {
		parent := loadOTLP(t, file)[0]
		llms := modelSpans(parent)
		m := &captureModel{steps: []step{says("Sorry, forecast unavailable.")}}
		f, err := Fork(t.Context(), m, parent, llms[1].ID, "Apologize on tool errors.")
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if len(m.seen) != 1 || !m.seen[0][3].Error {
			t.Fatalf("%s: expected tool error flag in msgs, got %+v", file, m.seen)
		}
		foundErrTool := false
		for _, s := range f.Spans {
			if s.Kind == trace.KindTool && s.Inherited && s.Status == "error" {
				foundErrTool = true
			}
		}
		if !foundErrTool {
			t.Errorf("%s: expected inherited error tool span", file)
		}
	}

	// Handmade trace without a system prompt still forks when given a new prompt.
	hm := loadOTLP(t, "handmade-structured-anyvalue-and-openinference-tool.json")[0]
	m = &captureModel{steps: []step{says("Maybe.")}}
	f, err = Fork(t.Context(), m, hm, "", "Answer briefly.")
	if err != nil {
		t.Fatalf("handmade fork: %v", err)
	}
	if m.seen[0][1].Content != "Will it rain?" || f.Spans[0].Output != "Maybe." {
		t.Fatalf("unexpected handmade fork: %+v", m.seen)
	}
}

func TestForkReceivedErrors(t *testing.T) {
	// No-content traces return ErrNoTraceContent.
	for _, file := range []string{
		"js-otel-openai-json-nocontent-bare.json",
		"js-otel-openai-protobuf-default.pb",
		"py-otel-openai-readme-env.pb",
	} {
		parent := loadOTLP(t, file)[0]
		if _, err := Fork(t.Context(), &captureModel{steps: []step{says("hi")}}, parent, "", "p"); !errors.Is(err, ErrNoTraceContent) {
			t.Errorf("%s: got %v, want ErrNoTraceContent", file, err)
		}
	}

	// Trace with no LLM spans returns ErrNotForkable.
	noLLM := &trace.Trace{ID: "t0", Source: trace.SourceOTLP, Spans: []trace.Span{{ID: "s1", Kind: trace.KindTool, Name: "foo"}}}
	if _, err := Fork(t.Context(), &captureModel{steps: []step{says("hi")}}, noLLM, "", "p"); !errors.Is(err, ErrNotForkable) {
		t.Errorf("no LLM spans: got %v, want ErrNotForkable", err)
	}

	// Non-LLM or unknown span ID returns ErrNotForkable.
	parent := loadOTLP(t, "js-openinference-openai-json-rooted.json")[0]
	if _, err := Fork(t.Context(), &captureModel{steps: []step{says("hi")}}, parent, "nope", "p"); !errors.Is(err, ErrNotForkable) {
		t.Errorf("unknown span: got %v, want ErrNotForkable", err)
	}
	for _, s := range parent.Spans {
		if s.Kind == trace.KindTool {
			if _, err := Fork(t.Context(), &captureModel{steps: []step{says("hi")}}, parent, s.ID, "p"); !errors.Is(err, ErrNotForkable) {
				t.Errorf("tool span: got %v, want ErrNotForkable", err)
			}
		}
	}

	// SimModel returns ErrNeedsModel on received OTLP traces.
	if _, err := Fork(t.Context(), SimModel{}, parent, "", "p"); !errors.Is(err, ErrNeedsModel) {
		t.Errorf("SimModel: got %v, want ErrNeedsModel", err)
	}
}

func TestForkReceivedIncludesDefinedUnusedTools(t *testing.T) {
	parent := &trace.Trace{
		ID:     "tdef",
		Source: trace.SourceOTLP,
		Spans: []trace.Span{{
			ID:    "llm1",
			Kind:  trace.KindLLM,
			Name:  "chat",
			Input: `[{"role":"user","parts":[{"type":"text","content":"Help me"}]}]`,
			Attrs: map[string]string{
				"gen_ai.tool.definitions": `[{"type":"function","function":{"name":"alert_user","description":"Send alert","parameters":{"type":"object","properties":{"msg":{"type":"string","description":"Message"}},"required":["msg"]}}}]`,
			},
		}},
	}
	m := &captureModel{steps: []step{says("Done.")}}
	if _, err := Fork(t.Context(), m, parent, "llm1", "Be helpful."); err != nil {
		t.Fatal(err)
	}
	if len(m.tools) != 1 || len(m.tools[0]) != 1 || m.tools[0][0].Name != "alert_user" || len(m.tools[0][0].Params) != 1 || !m.tools[0][0].Params[0].Required {
		t.Fatalf("expected alert_user tool from definitions, got %+v", m.tools)
	}
}
