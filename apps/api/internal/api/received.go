package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

func (s *Server) received(r *http.Request) (*trace.Trace, error) {
	t, err := s.data(r).Trace(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if t.Source != trace.SourceOTLP {
		return nil, httpError{http.StatusUnprocessableEntity, "only received traces can become cases: this one already comes from a case"}
	}
	return t, nil
}

// draftCase proposes a case from a received trace.
func (s *Server) draftCase(r *http.Request) (any, error) {
	t, err := s.received(r)
	if err != nil {
		return nil, err
	}
	return agent.FromTrace(t), nil
}

// addCase saves a received trace as a case of a project, or of a new one.
func (s *Server) addCase(r *http.Request) (any, error) {
	var in struct {
		ProjectID string
		Name      string
		Case      project.Case
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	t, err := s.received(r)
	if err != nil {
		return nil, err
	}
	draft := agent.FromTrace(t)
	in.Case.ID, in.Case.TraceID = "t"+agent.NewID(6), t.ID
	add := func(p *project.Project) error {
		agent.AddTools(p, draft.Tools)
		p.Cases = append(p.Cases, in.Case)
		if err := p.Clean(); err != nil {
			return httpError{http.StatusBadRequest, err.Error()}
		}
		// The setup page sends the whole project back, so it must fit in a request.
		if b, err := json.Marshal(p); err != nil || len(b) > maxProject-(64<<10) {
			return httpError{http.StatusUnprocessableEntity, "the tool answers in this trace are too large for a project"}
		}
		return nil
	}
	if in.ProjectID != "" {
		updated, err := s.data(r).UpdateProject(r.Context(), in.ProjectID, add)
		if err == nil && s.workspace != nil {
			if werr := s.workspace.Save(updated); werr != nil {
				return nil, werr
			}
		}
		return updated, err
	}
	if err := s.roomForProject(r); err != nil {
		return nil, err
	}
	p := project.Project{ID: agent.NewID(6), Name: in.Name, Prompt: cmp.Or(draft.Prompt, project.DefaultPrompt(s.lang(r))), CreatedAt: time.Now().UnixMilli()}
	if err := add(&p); err != nil {
		return nil, err
	}
	if s.workspace != nil {
		if _, err := s.workspace.Create(&p); err != nil {
			return nil, err
		}
	}
	return s.data(r).AddProject(r.Context(), p)
}

// origins scores the received traces behind a project's cases, by case id.
func (s *Server) origins(r *http.Request, p project.Project) (map[string]*trace.Trace, error) {
	out := map[string]*trace.Trace{}
	for _, c := range p.Cases {
		if c.TraceID == "" {
			continue
		}
		t, err := s.data(r).Trace(r.Context(), c.TraceID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		t.Checks = agent.EvaluateReceived(p.Setup(c), t)
		t.Spans = nil
		out[c.ID] = t
	}
	return out, nil
}

// setAgentKey saves the secret sent to a project's external agent. It is never returned.
func (s *Server) setAgentKey(r *http.Request) (any, error) {
	var in struct{ Key string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	p, err := s.data(r).Project(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(in.Key)
	if len(key) > 4096 || strings.ContainsFunc(key, func(c rune) bool { return c < ' ' || c > '~' }) {
		return nil, httpError{http.StatusBadRequest, "the key can only have letters, numbers and symbols"}
	}
	return map[string]bool{"ok": true}, s.data(r).SetAgentKey(r.Context(), p.ID, key)
}

func (s *Server) validAgent(p project.Project) error {
	if s.github != nil && p.AgentURL != "" && !strings.HasPrefix(strings.ToLower(p.AgentURL), "https://") {
		return httpError{http.StatusBadRequest, "the agent URL must start with https://"}
	}
	return nil
}

func (s *Server) roomForProject(r *http.Request) error {
	if s.github == nil {
		return nil
	}
	all, err := s.data(r).Projects(r.Context())
	if err == nil && len(all) >= maxProjects {
		err = httpError{http.StatusUnprocessableEntity, "you reached the limit of 50 projects: delete one first"}
	}
	return err
}
