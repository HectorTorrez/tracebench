package api

import (
	"testing"

	"tracebench/internal/agent"
)

func TestSuggestingTests(t *testing.T) {
	do(t, newServer(t), "POST", refunds+"/suggest", `{}`, 422, nil) // the simulated model can't

	m := &stubRealModel{reply: `{"tests":[{"title":"New","message":"Something else","checks":[{"kind":"replies"}]}]}`}
	h := newServerWith(t, m)
	var p struct{ ID string }
	do(t, h, "POST", "/api/projects", `{"name":"Mine"}`, 200, &p)
	at := "/api/projects/" + p.ID
	var out struct{ Suggestions []agent.Suggestion }
	do(t, h, "POST", at+"/suggest", `{}`, 200, &out)
	if len(out.Suggestions) != 1 || out.Suggestions[0].Case.Title != "New" {
		t.Fatalf("got %+v", out)
	}
	var b benchBody
	do(t, h, "GET", at, "", 200, &b)
	if len(b.Project.Cases) != 0 || len(b.Versions) != 0 {
		t.Fatal("suggesting must save nothing and run nothing")
	}
	do(t, h, "POST", "/api/projects/nope/suggest", `{}`, 404, nil)
	m.reply = "no idea"
	do(t, h, "POST", at+"/suggest", `{}`, 502, nil)
}
