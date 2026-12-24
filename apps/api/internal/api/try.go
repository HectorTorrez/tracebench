package api

import (
	"cmp"
	"net/http"
	"strings"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

const maxTryMessage = 4_000

// tryAgent sends one message to a project's agent, as saved, and returns what it answered.
// Nothing is stored, so a wrong URL or key is found before running every case.
func (s *Server) tryAgent(r *http.Request) (any, error) {
	var in struct{ Message string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	st := s.data(r)
	p, err := st.Project(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if p.AgentURL == "" {
		return nil, httpError{http.StatusUnprocessableEntity, "this project has no agent of its own"}
	}
	if err := s.validAgent(p); err != nil {
		return nil, err
	}
	message := cmp.Or(strings.TrimSpace(in.Message), "Hi")
	if len([]rune(message)) > maxTryMessage {
		return nil, httpError{http.StatusBadRequest, "the message is too long"}
	}
	if err := s.spend(r, "runs", 1, runsPerHour); err != nil {
		return nil, err
	}
	key, err := st.Secret(r.Context(), store.AgentKey(p.ID))
	if err != nil {
		return nil, err
	}
	began := time.Now()
	setup := p.Setup(project.Case{ID: "try", Title: "try", Message: message, Checks: []project.Check{{Kind: project.Replies}}})
	t, err := s.remote.Run(agent.WithBatch(r.Context()), key, p.Prompt, setup)
	if err != nil {
		return nil, err
	}
	calls := []string{}
	for _, sp := range t.Spans {
		if sp.Kind == trace.KindTool {
			calls = append(calls, sp.Name)
		}
	}
	return map[string]any{"ok": t.Passed(), "reply": t.Spans[0].Output, "tools": calls, "durationMs": float64(time.Since(began).Milliseconds())}, nil
}
