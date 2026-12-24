package api

import (
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

// busyServer has the data of a team that has used TraceBench for a while: 10 projects
// with 100 cases and 20 versions each, 20,000 runs in all.
func busyServer(b *testing.B) (*Server, string) {
	b.Helper()
	st, err := store.Open(filepath.Join(b.TempDir(), "busy.db"), "")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { st.Close() })
	first := ""
	for i := range 10 {
		p := project.Project{ID: agent.NewID(6), Name: fmt.Sprintf("Project %d", i), Prompt: "Be kind.", CreatedAt: int64(i + 1)}
		for c := range 100 {
			p.Cases = append(p.Cases, project.Case{ID: fmt.Sprintf("c%d", c), Title: fmt.Sprintf("Case %d", c), Message: "Where is my order?",
				Checks: []project.Check{{Kind: project.Replies}, {Kind: project.ReplyContains, Text: "order"}}})
		}
		if err := p.Clean(); err != nil {
			b.Fatal(err)
		}
		var runs []store.Run
		for v := range 20 {
			run := store.Run{Text: fmt.Sprintf("Be kind. Version %d", v)}
			for _, c := range p.Cases {
				setup := p.Setup(c)
				t := &trace.Trace{ID: agent.NewID(16), Name: c.Title, Source: trace.SourceDemo, ProjectID: p.ID, CaseID: c.ID, Model: "stub", Setup: &setup, SetupKey: setup.Key(),
					PromptText: run.Text, CreatedAt: int64(v*1000 + 1),
					Checks: []trace.Check{{Label: "Replies", Pass: true, Got: "Here is your order"}, {Label: "The reply mentions order", Pass: v%2 == 0, Got: "Here it is"}},
					Spans:  []trace.Span{{ID: agent.NewID(8), Name: "agent", Kind: trace.KindAgent, Status: "ok", EndMs: 900, Input: c.Message, Output: "Here is your order"}}}
				t.Summarize()
				run.Traces = append(run.Traces, t)
			}
			runs = append(runs, run)
		}
		if _, err := st.AddProject(b.Context(), p, runs...); err != nil {
			b.Fatal(err)
		}
		if first == "" {
			first = p.ID
		}
	}
	srv, err := New(b.Context(), st, agent.SimModel{}, fstest.MapFS{"index.html": {Data: []byte("ok")}}, project.English)
	if err != nil {
		b.Fatal(err)
	}
	return srv, first
}

func BenchmarkBusyServer(b *testing.B) {
	srv, id := busyServer(b)
	h := srv.Handler()
	for name, path := range map[string]string{"projects": "/api/projects", "project": "/api/projects/" + id, "traces": "/api/traces?source=demo"} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+path, nil))
				if w.Code != 200 {
					b.Fatal(w.Code, w.Body.String())
				}
				b.ReportMetric(float64(w.Body.Len())/1024, "KB")
			}
		})
	}
}
