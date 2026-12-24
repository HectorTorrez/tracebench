package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
)

// gate is a model that waits until the test lets it answer, and can fail single cases.
type gate struct {
	agent.SimModel
	entered chan struct{}
	open    chan struct{}
	once    sync.Once
	fail    func(project.Case) error
}

func newGate() *gate { return &gate{entered: make(chan struct{}), open: make(chan struct{})} }

func (g *gate) Next(ctx context.Context, s project.Setup, msgs []agent.Message) (agent.Turn, error) {
	if g.fail != nil {
		if err := g.fail(s.Case); err != nil {
			return agent.Turn{}, err
		}
		return g.SimModel.Next(ctx, s, msgs)
	}
	g.once.Do(func() { close(g.entered) })
	select {
	case <-g.open:
		return g.SimModel.Next(ctx, s, msgs)
	case <-ctx.Done():
		return agent.Turn{}, ctx.Err()
	}
}

// gated is a server whose examples are ready and whose next run waits on the gate.
func gated(t *testing.T) (*Server, http.Handler, *gate) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s, err := New(t.Context(), st, agent.SimModel{}, fstest.MapFS{"index.html": {Data: []byte("app")}}, project.English)
	if err != nil {
		t.Fatal(err)
	}
	s.AllowedHosts = []string{"example.com"}
	g := newGate()
	s.model = g
	return s, s.Handler(), g
}

type answer struct {
	code int
	body string
}

func send(ctx context.Context, h http.Handler, method, path, body string) answer {
	r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return answer{w.Code, w.Body.String()}
}

func background(h http.Handler, method, path, body string) chan answer {
	out := make(chan answer, 1)
	go func() { out <- send(context.Background(), h, method, path, body) }()
	return out
}

func TestARunOutlivesTheBrowser(t *testing.T) {
	_, h, g := gated(t)
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan answer, 1)
	go func() { done <- send(ctx, h, "POST", refunds+"/versions", `{"text":"new prompt"}`) }()
	<-g.entered
	leave()

	var b struct {
		benchBody
		Running *progress
	}
	do(t, h, "GET", refunds, "", 200, &b)
	if b.Running == nil || b.Running.Text != "new prompt" || b.Running.Total != 8 || b.Running.StartedAt == 0 {
		t.Fatalf("got %+v", b.Running)
	}
	for _, path := range []string{"/versions", "/reset"} {
		if a := send(t.Context(), h, "POST", refunds+path, `{"text":"again"}`); a.code != 409 || !strings.Contains(a.body, "this project is already running") {
			t.Errorf("%s: got %+v", path, a)
		}
	}
	// Editing meanwhile is fine, and the run changes nothing but the prompt.
	p := b.Project
	p.Name, p.Prompt = "Renamed", ""
	do(t, h, "PUT", refunds, body(t, p), 200, &p)
	close(g.open)
	<-done
	b.Running = nil
	do(t, h, "GET", refunds, "", 200, &b)
	if len(b.Versions) != 3 || b.Project.Prompt != "new prompt" || b.Project.Name != "Renamed" || b.Project.Revision != p.Revision || b.Running != nil {
		t.Fatalf("got %d versions, running %v and %q %q at %d", len(b.Versions), b.Running, b.Project.Name, b.Project.Prompt, b.Project.Revision)
	}
}

func TestStoppingARun(t *testing.T) {
	_, h, g := gated(t)
	do(t, h, "DELETE", refunds+"/run", `{}`, 200, nil) // nothing to stop
	do(t, h, "DELETE", "/api/projects/nope/run", `{}`, 404, nil)
	done := background(h, "POST", refunds+"/versions", `{"text":"p"}`)
	<-g.entered
	do(t, h, "DELETE", refunds+"/run", `{}`, 200, nil)
	if a := <-done; a.code != 409 || !strings.Contains(a.body, "the run was stopped") {
		t.Errorf("got %+v", a)
	}
	var b benchBody
	do(t, h, "GET", refunds, "", 200, &b)
	if len(b.Versions) != 2 {
		t.Errorf("got %d versions", len(b.Versions))
	}
	close(g.open)
	do(t, h, "POST", refunds+"/versions", `{"text":"p"}`, 200, nil)
}

func TestOnlyTheRunningProjectWaits(t *testing.T) {
	_, h, g := gated(t)
	done := background(h, "POST", refunds+"/versions", `{"text":"p"}`)
	<-g.entered
	do(t, h, "DELETE", "/api/projects/appointments", `{}`, 200, nil)
	do(t, h, "DELETE", refunds, `{}`, 200, nil)
	if a := <-done; a.code != 409 {
		t.Errorf("got %+v", a)
	}
	do(t, h, "GET", refunds, "", 404, nil)
}

func TestOneBadCaseDoesntLoseTheOthers(t *testing.T) {
	_, h, g := gated(t)
	g.fail = func(c project.Case) error {
		switch c.ID {
		case "late":
			return agent.CaseError{Msg: "the model stopped early"}
		case "status":
			var empty []string
			_ = empty[len(c.ID)] // a bug
		}
		return nil
	}
	do(t, h, "POST", refunds+"/versions", `{"text":"p"}`, 200, nil)
	var b benchBody
	do(t, h, "GET", refunds, "", 200, &b)
	results := b.Versions[2].Results
	if len(results) != 8 {
		t.Fatalf("got %d results", len(results))
	}
	for id, want := range map[string]string{"late": "the model stopped early", "status": "TraceBench failed"} {
		if r := results[id]; r.Status != "error" || r.Passed() || !strings.Contains(r.Checks[0].Got, want) || r.SetupKey != b.Keys[id] {
			t.Errorf("%s: got %+v", id, r)
		}
	}
}

func TestStaleSavesAreRefused(t *testing.T) {
	h := newServer(t)
	var b benchBody
	do(t, h, "GET", refunds, "", 200, &b)
	first, second := b.Project, b.Project
	first.Name, first.Prompt = "First", ""
	do(t, h, "PUT", refunds, body(t, first), 200, &first)
	if first.Revision != second.Revision+1 || first.Prompt != second.Prompt {
		t.Errorf("got revision %d after %d, prompt %q", first.Revision, second.Revision, first.Prompt)
	}
	var e struct{ Error string }
	do(t, h, "PUT", refunds, body(t, second), 409, &e)
	if e.Error != "this project changed somewhere else" {
		t.Errorf("got %q", e.Error)
	}
	first.Name = "Again"
	do(t, h, "PUT", refunds, body(t, first), 200, nil)
	second.Revision = 0
	do(t, h, "PUT", refunds, body(t, second), 200, nil)
	do(t, h, "POST", refunds+"/reset", `{}`, 200, nil)
	do(t, h, "PUT", refunds, body(t, first), 409, nil) // a reset is a change too
}

func TestADeletedProjectStaysDeleted(t *testing.T) {
	h := newServer(t)
	for i := range 20 {
		var p project.Project
		do(t, h, "POST", "/api/projects", `{"example":"refunds"}`, 200, &p)
		at := "/api/projects/" + p.ID
		p.Revision = 0
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() { send(t.Context(), h, "PUT", at, body(t, p)) })
			wg.Go(func() { send(t.Context(), h, "POST", at+"/reset", `{}`) })
			wg.Go(func() { send(t.Context(), h, "POST", at+"/versions", `{"text":"p"}`) })
		}
		wg.Go(func() {
			if a := send(t.Context(), h, "DELETE", at, `{}`); a.code != 200 {
				t.Errorf("got %+v", a)
			}
		})
		wg.Wait()
		if a := send(t.Context(), h, "GET", at, ""); a.code != 404 {
			t.Fatalf("project %d came back", i)
		}
	}
}

func TestLeavingStopsTheWorkInProgress(t *testing.T) {
	srv, signIn, st := publicServerWith(t)
	ana := signIn("1")
	var list []summary
	ana.do("GET", "/api/projects", "", 200, &list)
	at := "/api/projects/" + list[0].ID
	var b benchBody
	ana.do("GET", at, "", 200, &b)
	run := b.Versions[0].Results["late"].ID
	parent, err := st.As("gh:1").Trace(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	g := newGate()
	srv.model = g
	var wg sync.WaitGroup
	wg.Go(func() { ana.do("POST", at+"/versions", `{"text":"p"}`, 409, nil) })
	wg.Go(func() {
		ana.do("POST", "/api/traces/"+run+"/fork", fmt.Sprintf(`{"spanId":%q,"prompt":"p"}`, parent.Checks[0].SpanID), 409, nil)
	})
	for srv.count() < 2 {
		time.Sleep(time.Millisecond)
	}
	ana.do("DELETE", "/api/account", `{}`, 200, nil)
	wg.Wait()
	if left, err := st.As("gh:1").Traces(t.Context(), store.Filter{Before: 1 << 60, Limit: 10}); err != nil || len(left) != 0 {
		t.Errorf("%d traces left, %v", len(left), err)
	}
}

func (s *Server) count() int {
	s.jobs.mu.Lock()
	defer s.jobs.mu.Unlock()
	return len(s.jobs.all)
}

func TestStopRefusesNewWork(t *testing.T) {
	s, h, g := gated(t)
	done := background(h, "POST", refunds+"/versions", `{"text":"p"}`)
	<-g.entered
	if err := s.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a := <-done; a.code != 503 {
		t.Errorf("got %+v", a)
	}
	do(t, h, "POST", refunds+"/versions", `{"text":"p"}`, 503, nil)
	var out json.RawMessage
	do(t, h, "GET", refunds, "", 200, &out)
}
