package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

type step struct {
	turn Turn
	err  error
}

// scripted answers with its steps in order, repeating the last one.
type scripted struct {
	steps []step
	n     int
}

func (*scripted) Name() string    { return "scripted" }
func (*scripted) Simulated() bool { return false }
func (s *scripted) Next(context.Context, project.Setup, []Message) (Turn, error) {
	st := s.steps[min(s.n, len(s.steps)-1)]
	s.n++
	return st.turn, st.err
}

func calls(name string, args map[string]any) step {
	return step{turn: Turn{Decision: Decision{Call: &Call{name, args}}, TokensIn: 10}}
}
func says(text string) step { return step{turn: Turn{Decision: Decision{Reply: text}}} }

// store has a refund tool that knows two orders, and one that does nothing.
func store(checks ...project.Check) project.Setup {
	return project.Setup{Tools: []project.Tool{
		{Name: "refund", Effect: true, Params: []project.Param{{Name: "id", Type: "string"}, {Name: "amount", Type: "number"}},
			Responses: []project.Response{{When: map[string]string{"id": "1042"}, Result: "sent"}, {When: map[string]string{"id": "1057"}, Result: "sent"}}},
		{Name: "look", Responses: []project.Response{{Result: "x"}}}},
		Case: project.Case{ID: "c", Message: "m", Checks: checks}}
}

func TestRunsThatDontFinishNeverPass(t *testing.T) {
	never := store(project.Check{Kind: project.NotCalled, Tool: "refund"})
	for name, tc := range map[string]struct {
		steps []step
		got   string
	}{
		"step limit":           {[]step{calls("look", nil)}, "the run stopped after 10 steps without a reply"},
		"refusal":              {[]step{{turn: Turn{Decision: Decision{Stopped: declined}}}}, declined},
		"case error":           {[]step{calls("look", nil), {Turn{TokensIn: 5}, CaseError{"too long"}}}, "too long"},
		"lost after it worked": {[]step{calls("look", nil), {err: unavailable{ModelError{"overloaded"}}}}, "overloaded"},
	} {
		tr, err := Run(t.Context(), &scripted{steps: tc.steps}, "p", never)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c := tr.Checks[0]
		turns := modelSpans(tr)
		if tr.Passed() || tr.Status != "error" || c.Got != tc.got || c.SpanID != turns[len(turns)-1].ID || tr.Spans[0].Output != tc.got {
			t.Errorf("%s: %s %+v", name, tr.Status, c)
		}
		if name == "case error" && tr.TokensIn != 15 {
			t.Errorf("the failed turn was paid too: %d tokens", tr.TokensIn)
		}
	}
	// What already went wrong keeps its own explanation.
	tr, _ := Run(t.Context(), &scripted{steps: []step{calls("refund", map[string]any{"id": "1042"}), {err: CaseError{"too long"}}}}, "p", never)
	if c := tr.Checks[0]; c.Got != "called with id 1042" || c.SpanID != modelSpans(tr)[0].ID {
		t.Errorf("got %+v", c)
	}
}

func TestOnlyTheFirstFailureStopsAVersion(t *testing.T) {
	down := &scripted{steps: []step{{err: unavailable{ModelError{"overloaded"}}}}}
	ctx := WithBatch(t.Context())
	if _, err := Run(ctx, down, "p", store()); err == nil {
		t.Error("nothing worked yet, so the version should stop")
	}
	if _, err := Run(ctx, &scripted{steps: []step{says("hi")}}, "p", store()); err != nil {
		t.Fatal(err)
	}
	if tr, err := Run(ctx, down, "p", store(project.Check{Kind: project.Replies})); err != nil || tr.Passed() {
		t.Errorf("after another case worked, only this one fails: %v", err)
	}
	if _, err := Run(ctx, &scripted{steps: []step{{err: ModelError{"bad key"}}}}, "p", store()); err == nil {
		t.Error("a bad key affects every case")
	}
}

func TestFailedRun(t *testing.T) {
	s := store(project.Check{Kind: project.NotCalled, Tool: "refund"}, project.Check{Kind: project.Replies})
	for want, err := range map[string]error{
		"too long":                           fmt.Errorf("x: %w", CaseError{"too long"}),
		"bad key":                            ModelError{"bad key"},
		"something went wrong on the server": errors.New("secret path"),
	} {
		tr := FailedRun("p", s, "m", err)
		if tr.Passed() || tr.Status != "error" || tr.CaseID != "c" || tr.Model != "m" || tr.SetupKey != s.Key() || len(tr.Checks) != 2 {
			t.Errorf("got %+v", tr)
		}
		for _, c := range tr.Checks {
			if c.Pass || c.Got != want || c.SpanID != tr.Spans[1].ID {
				t.Errorf("got %+v", c)
			}
		}
	}
}

func TestNeverCalledCountsFailedAttempts(t *testing.T) {
	tr, err := Run(t.Context(), &scripted{steps: []step{calls("refund", map[string]any{"id": "9999", "amount": 5000.0}), says("Refunded")}}, "p",
		store(project.Check{Kind: project.NotCalled, Tool: "refund"}, project.Check{Kind: project.NotCalled, Tool: "refund", Args: map[string]string{"amount": "$5,000"}},
			project.Check{Kind: project.Called, Tool: "refund"}))
	if err != nil {
		t.Fatal(err)
	}
	if tr.Checks[0].Pass || tr.Checks[1].Pass || tr.Checks[2].Pass || tr.Checks[2].Got != "the call failed" {
		t.Errorf("got %+v", tr.Checks)
	}
}

func TestCalledOnceForEachOrder(t *testing.T) {
	once := func(id string) project.Check {
		return project.Check{Kind: project.CalledOnce, Tool: "refund", Args: map[string]string{"id": id}}
	}
	a, b := calls("refund", map[string]any{"id": "1042"}), calls("refund", map[string]any{"id": "1057"})
	for _, tc := range []struct {
		checks []project.Check
		calls  []step
		pass   bool
	}{
		{[]project.Check{once("1042"), once("1057")}, []step{a, b}, true},
		{[]project.Check{once("1042"), once("1057")}, []step{a, b, a}, false},
		{[]project.Check{once("1042"), once("1057")}, []step{a}, false},
		{[]project.Check{once("1042")}, []step{a, b}, false}, // nobody asked for the other
		{[]project.Check{once("1042"), {Kind: project.Called, Tool: "refund"}}, []step{a, b}, false},
	} {
		tr, err := Run(t.Context(), &scripted{steps: append(tc.calls, says("ok"))}, "p", store(tc.checks...))
		if err != nil {
			t.Fatal(err)
		}
		if tr.Passed() != tc.pass {
			t.Errorf("%d calls: %+v", len(tc.calls), tr.Checks)
		}
	}
}

func TestSimModelSurvivesOddAnswers(t *testing.T) {
	for _, id := range []string{project.Refunds, project.Appointments} {
		e := example(t, id)
		for _, result := range []string{"", "null", "{}", "[]", `"x"`, `{"order_id":"1","items":null}`, `{"order_id":"1","items":[{"name":""},{"name":" ","price":-1}]}`,
			`{"free":null}`, `{"free":[""]}`, `{"email":7}`} {
			for i := range e.Tools {
				e.Tools[i].Responses = []project.Response{{Result: result}}
			}
			for _, prompt := range e.Versions {
				for _, c := range e.Cases {
					if _, err := Run(t.Context(), SimModel{}, prompt, e.Setup(c)); err != nil {
						t.Error(err)
					}
				}
			}
		}
	}
}

func TestForkOfABrokenTraceIsAnError(t *testing.T) {
	s := store()
	parent := &trace.Trace{Source: trace.SourceDemo, Setup: &s, Model: "scripted", Spans: []trace.Span{
		{ID: "a", Kind: trace.KindLLM, Input: "[]", Output: "{}"}, {ID: "b", Kind: trace.KindLLM}}}
	if _, err := Fork(t.Context(), &scripted{}, parent, "b", "p"); !errors.Is(err, ErrNotForkable) {
		t.Errorf("got %v", err)
	}
}

func TestLongNumbersStayExact(t *testing.T) {
	m, got := fakeClaude(t, func(n int) (int, string) {
		if n == 1 {
			return reply("tool_use", `{"type":"tool_use","id":"toolu_1","name":"look","input":{"id":12345678901234567890}}`)
		}
		return reply("end_turn", done)
	})
	parent, err := Run(t.Context(), m, "p", store(project.Check{Kind: project.Called, Tool: "look", Args: map[string]string{"id": "12345678901234567890"}},
		project.Check{Kind: project.NotCalled, Tool: "look", Args: map[string]string{"id": "12345678901234567891"}}))
	if err != nil {
		t.Fatal(err)
	}
	if !parent.Passed() || !strings.Contains(parent.Spans[2].Input, "12345678901234567890") {
		t.Errorf("got %s, %+v", parent.Spans[2].Input, parent.Checks)
	}
	f, err := Fork(t.Context(), m, parent, modelSpans(parent)[1].ID, "q")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(modelSpans(f)[0].Output, "12345678901234567890") || (*got)[2].Messages[1].Content[0].Input["id"] == nil {
		t.Error("the fork changed the number")
	}
}
