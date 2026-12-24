package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

func TestUnchangedAnswersAreNotSentAgain(t *testing.T) {
	h := newServer(t)
	first := get(h, "http://localhost/api/projects")
	tag := first.Header().Get("ETag")
	if tag == "" || first.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("got %v", first.Header())
	}
	if again := get(h, "http://localhost/api/projects", "If-None-Match", tag); again.Code != 304 || again.Body.Len() != 0 {
		t.Fatalf("got %d with %d bytes", again.Code, again.Body.Len())
	}
	do(t, h, "POST", "/api/projects", `{"name":"Another"}`, 200, nil)
	if changed := get(h, "http://localhost/api/projects", "If-None-Match", tag); changed.Code != 200 {
		t.Fatalf("got %d after a change", changed.Code)
	}
	if missing := get(h, "http://localhost/api/projects/nope"); missing.Header().Get("ETag") != "" {
		t.Fatal("errors must not be kept")
	}
}

func TestFindingAndDeletingTraces(t *testing.T) {
	h := newServer(t)
	do(t, h, "POST", "/v1/traces", failedTrace, 200, nil)
	var list []trace.Trace
	count := func(query string) int {
		t.Helper()
		do(t, h, "GET", "/api/traces?limit=1000&"+query, "", 200, &list)
		return len(list)
	}
	runs := count("source=demo")
	failed, ok := count("source=demo&status=failed"), count("source=demo&status=ok")
	if failed == 0 || ok == 0 || failed+ok != runs {
		t.Fatalf("%d failed and %d ok of %d", failed, ok, runs)
	}
	if count("source=otlp&status=failed") != 1 || count("source=otlp&status=ok") != 0 {
		t.Fatal("a received trace with an error failed")
	}
	if n := count("project=refunds"); n == 0 || n == runs {
		t.Fatalf("got %d of %d", n, runs)
	}
	if count("q=SIMPLE+r%C3%A9fund") == 0 || count("q=nothing+like+this") != 0 {
		t.Fatal("the search should ignore capitals and accents")
	}
	do(t, h, "GET", "/api/traces?status=maybe", "", 400, nil)

	run := func() string { count("source=demo"); return list[0].ID }()
	var out struct{ Deleted int }
	do(t, h, "POST", "/api/traces/delete", `{"ids":["ab02","`+run+`"]}`, 200, &out)
	if out.Deleted != 1 || count("source=demo") != runs || count("source=otlp") != 0 {
		t.Fatalf("deleted %d: only the received one should go", out.Deleted)
	}
	do(t, h, "POST", "/api/traces/delete", `{"ids":[]}`, 400, nil)
}

func TestImportingAProject(t *testing.T) {
	h := newServer(t)
	var b benchBody
	do(t, h, "GET", refunds, "", 200, &b)
	b.Project.Example, b.Project.Name = "unknown", "Brought here"
	b.Project.Cases[0].TraceID = "elsewhere"
	var p project.Project
	do(t, h, "POST", "/api/projects", body(t, map[string]any{"project": b.Project}), 200, &p)
	if p.ID == b.Project.ID || p.Name != "Brought here" || p.Example != "" || len(p.Cases) != len(b.Project.Cases) || p.Cases[0].TraceID != "" {
		t.Fatalf("got %+v", p)
	}
	b.Project.Cases[0].Checks = nil
	do(t, h, "POST", "/api/projects", body(t, map[string]any{"project": b.Project}), 400, nil)
}

func TestTrendOfAProject(t *testing.T) {
	h := newServer(t)
	var list []summary
	do(t, h, "GET", "/api/projects", "", 200, &list)
	if s := list[0]; s.Versions != 2 || len(s.Trend) != 2 || s.Trend[1].N != 2 || s.Trend[1].Passing != 4 || s.Trend[1].Total != 8 {
		t.Fatalf("got %+v", s)
	}
}

func TestTryingAnAgent(t *testing.T) {
	status := 200
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s3cret" {
			status = 401
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"reply":"Hello.","toolCalls":[{"name":"greet","result":"ok"}]}`)
	}))
	defer external.Close()
	h := newServer(t)
	var p project.Project
	do(t, h, "POST", "/api/projects", `{"name":"Mine","agentUrl":"`+external.URL+`"}`, 200, &p)
	at := "/api/projects/" + p.ID
	do(t, h, "PUT", at+"/agent-key", `{"key":"s3cret"}`, 200, nil)
	var out struct {
		OK    bool
		Reply string
		Tools []string
	}
	do(t, h, "POST", at+"/try-agent", `{"message":"Hi"}`, 200, &out)
	if !out.OK || out.Reply != "Hello." || len(out.Tools) != 1 {
		t.Fatalf("got %+v", out)
	}
	status = 500
	do(t, h, "POST", at+"/try-agent", `{}`, 200, &out)
	if out.OK || !strings.Contains(out.Reply, "500") {
		t.Fatalf("a crash should say so: %+v", out)
	}
	status = 401
	do(t, h, "POST", at+"/try-agent", `{}`, 502, nil)
	do(t, h, "POST", refunds+"/try-agent", `{}`, 422, nil)
	var b benchBody
	do(t, h, "GET", at, "", 200, &b)
	if len(b.Versions) != 0 {
		t.Fatal("trying an agent must save nothing")
	}
}

func TestASharedRunHidesTheAgent(t *testing.T) {
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"reply":"Hello."}`)
	}))
	defer external.Close()
	h := newServer(t)
	var p project.Project
	do(t, h, "POST", "/api/projects", `{"name":"Mine","agentUrl":"`+external.URL+`/private-path"}`, 200, &p)
	p.Revision = 0
	p.Cases = []project.Case{{ID: "a", Title: "A", Message: "Hi", Checks: []project.Check{{Kind: project.Replies}}}}
	at := "/api/projects/" + p.ID
	do(t, h, "PUT", at, body(t, p), 200, nil)
	do(t, h, "POST", at+"/versions", `{"text":"p"}`, 200, nil)
	var b benchBody
	do(t, h, "GET", at, "", 200, &b)
	var link struct{ Token string }
	do(t, h, "POST", "/api/shares", `{"kind":"trace","targetId":"`+b.Versions[0].Results["a"].ID+`"}`, 200, &link)
	var shared json.RawMessage
	do(t, h, "GET", "/api/share/"+link.Token, "", 200, &shared)
	if strings.Contains(string(shared), "private-path") {
		t.Fatalf("the link shows where the agent lives: %s", shared)
	}
}
