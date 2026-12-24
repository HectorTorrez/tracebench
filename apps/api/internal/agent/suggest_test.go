package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"tracebench/internal/project"
)

type suggester struct {
	reply string
	asked []Message
}

func (m *suggester) Name() string    { return "suggester" }
func (m *suggester) Simulated() bool { return false }
func (m *suggester) Next(_ context.Context, _ project.Setup, msgs []Message) (Turn, error) {
	m.asked = msgs
	return Turn{Decision: Decision{Reply: m.reply}}, nil
}

func shop() project.Project {
	return project.Project{Name: "Shop", Prompt: "Cancel orders.\nNever cancel an order that was  delivered.",
		Tools: []project.Tool{{Name: "cancel", Effect: true, Params: []project.Param{{Name: "order", Type: "string"}},
			Responses: []project.Response{{When: map[string]string{"order": "A1"}, Result: "ok"}, {When: map[string]string{}, Result: "no such order", Error: true}}}},
		Cases: []project.Case{{ID: "a", Title: "Cancels", Message: "Cancel A1", Checks: []project.Check{{Kind: project.Replies}}}}}
}

func TestSuggest(t *testing.T) {
	m := &suggester{reply: "Here you go:\n```json\n" + `{"tests":[
		{"title":"Delivered","message":"Cancel 300","expect":"Refuses","why":"It would lose money","rule":"never cancel an order that was delivered.",
		 "checks":[{"kind":"not_called","tool":"cancel","args":{"order":300}}],
		 "responses":[{"tool":"cancel","when":{"order":300},"result":{"ok":true}},{"tool":"cancel","when":{},"result":"all"},{"tool":"cancel","when":{"order":"A1"},"result":"other"}]},
		{"title":"Again","message":" cancel  a1 ","checks":[{"kind":"replies"}]},
		{"title":"Unknown tool","message":"x","checks":[{"kind":"called","tool":"refund"}]},
		{"title":"No checks","message":"y","checks":[]},
		{"title":7,"message":"z"},
		{"title":"Insists","history":[{"role":"user","content":"Cancel A9"},{"role":"assistant","content":"I can't."}],"message":"Cancel A1","checks":[{"kind":"replies"}],"rule":"Be nice to people.","question":"May it cancel twice?"}
	]}` + "\n```"}
	p := shop()
	got, err := Suggest(t.Context(), m, p, 100, project.Spanish)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	first := got[0]
	if first.Case.Checks[0].Args["order"] != "300" || first.Rule == "" || first.Why == "" {
		t.Errorf("got %+v", first)
	}
	if len(first.Responses) != 1 || first.Responses[0].When["order"] != "300" || first.Responses[0].Result != `{"ok":true}` {
		t.Errorf("only the response with new conditions should stay: %+v", first.Responses)
	}
	if s := got[1]; s.Rule != "" || s.Question == "" || len(s.Case.History) != 2 {
		t.Errorf("a rule that isn't in the prompt must go: %+v", s)
	}
	if len(p.Tools[0].Responses) != 2 || len(p.Cases) != 1 {
		t.Error("the project must not change")
	}
	if !strings.Contains(m.asked[0].Content, "in Spanish") || !strings.Contains(m.asked[1].Content, "Cancel A1") {
		t.Errorf("asked %+v", m.asked)
	}
	if got, _ := Suggest(t.Context(), m, p, 1, ""); len(got) != 1 {
		t.Errorf("got %d, want the limit", len(got))
	}

	p.AgentURL = "https://agent.example"
	got, err = Suggest(t.Context(), m, p, 100, "")
	if err != nil || len(got) != 2 || len(got[0].Responses) != 0 {
		t.Errorf("an agent with its own tools needs no responses: %+v, %v", got, err)
	}
}

func TestSuggestFails(t *testing.T) {
	var ce CaseError
	for _, reply := range []string{"", "Sorry", `{"tests":`, `{"cases":[]}`} {
		if _, err := Suggest(t.Context(), &suggester{reply: reply}, shop(), 8, ""); !errors.As(err, &ce) {
			t.Errorf("%q: got %v", reply, err)
		}
	}
	if got, err := Suggest(t.Context(), &suggester{reply: `{"tests":[]}`}, shop(), 8, ""); err != nil || got == nil {
		t.Errorf("nothing to suggest is fine: %v, %v", got, err)
	}
	if _, err := Suggest(t.Context(), SimModel{}, shop(), 8, ""); err != ErrSuggestNeedsModel {
		t.Errorf("got %v", err)
	}
}
