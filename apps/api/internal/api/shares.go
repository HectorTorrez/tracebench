package api

import (
	"net/http"
	"strconv"

	"tracebench/internal/store"
	"tracebench/internal/trace"
)

func (s *Server) createShare(r *http.Request) (any, error) {
	var in struct {
		Kind      string `json:"kind"` // trace | version
		TargetID  string `json:"targetId"`
		ProjectID string `json:"projectId"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	st := s.data(r)
	switch in.Kind {
	case store.ShareTrace:
		t, err := st.Trace(r.Context(), in.TargetID)
		if err != nil {
			return nil, err
		}
		in.ProjectID = t.ProjectID
	case store.ShareVersion:
		if in.ProjectID == "" {
			return nil, httpError{http.StatusBadRequest, "projectId is required when sharing a version"}
		}
		prompts, err := st.Prompts(r.Context(), in.ProjectID)
		if err != nil {
			return nil, err
		}
		found := false
		for _, p := range prompts {
			if strconv.FormatInt(p.ID, 10) == in.TargetID {
				found = true
				break
			}
		}
		if !found {
			return nil, store.ErrNotFound
		}
	default:
		return nil, httpError{http.StatusBadRequest, "share kind must be trace or version"}
	}
	sh, err := st.CreateShare(r.Context(), in.Kind, in.TargetID, in.ProjectID, userOf(r).Login)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"token":     sh.Token,
		"kind":      sh.Kind,
		"targetId":  sh.TargetID,
		"projectId": sh.ProjectID,
		"url":       "/share/" + sh.Token,
	}, nil
}

func (s *Server) deleteShare(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	if err := s.data(r).DeleteShare(r.Context(), r.PathValue("token")); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) shares(r *http.Request) (any, error) { return s.data(r).Shares(r.Context()) }

// published takes out of a run what whoever shares it didn't mean to show: where their own
// agent lives.
func published(t *trace.Trace) *trace.Trace {
	t.FillSetup()
	if t.Setup != nil {
		setup := *t.Setup
		setup.AgentURL, setup.Case.TraceID = "", ""
		t.Setup = &setup
	}
	return t
}

// publicShareTrace is a run of a shared version. It has no link of its own, so revoking the
// version's hides its runs too.
func (s *Server) publicShareTrace(r *http.Request) (any, error) {
	sh, err := s.store.ShareByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		return nil, err
	}
	t, err := s.store.As(sh.OwnerID).Trace(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if sh.Kind != store.ShareVersion || t.PromptID == 0 || strconv.FormatInt(t.PromptID, 10) != sh.TargetID {
		return nil, store.ErrNotFound
	}
	return map[string]any{"kind": store.ShareTrace, "token": sh.Token, "createdAt": sh.CreatedAt, "createdBy": sh.CreatedBy, "trace": published(t)}, nil
}

// publicShare returns a read-only snapshot for a share link without requiring sign-in.
func (s *Server) publicShare(r *http.Request) (any, error) {
	sh, err := s.store.ShareByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		return nil, err
	}
	st := s.store.As(sh.OwnerID)
	switch sh.Kind {
	case store.ShareTrace:
		t, err := st.Trace(r.Context(), sh.TargetID)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"kind":      store.ShareTrace,
			"token":     sh.Token,
			"createdAt": sh.CreatedAt,
			"createdBy": sh.CreatedBy,
			"trace":     published(t),
		}, nil
	case store.ShareVersion:
		p, err := st.Project(r.Context(), sh.ProjectID)
		if err != nil {
			return nil, err
		}
		prompts, err := st.Prompts(r.Context(), p.ID)
		if err != nil {
			return nil, err
		}
		var prompt *store.Prompt
		for i := range prompts {
			if strconv.FormatInt(prompts[i].ID, 10) == sh.TargetID {
				prompt = &prompts[i]
				break
			}
		}
		if prompt == nil {
			return nil, store.ErrNotFound
		}
		traces, err := st.VersionTraces(r.Context(), p.ID, prompt.ID)
		if err != nil {
			return nil, err
		}
		byCase := map[string][]trace.Trace{}
		for _, t := range traces {
			t.FillSetup()
			t.PromptText, t.Setup = "", nil
			byCase[t.CaseID] = append(byCase[t.CaseID], t)
		}
		v := version{Prompt: *prompt, Results: map[string]trace.Trace{}, Stats: map[string]stats{}}
		for id, attempts := range byCase {
			v.Results[id], v.Stats[id] = tally(attempts)
		}
		keys := map[string]string{}
		for _, c := range p.Cases {
			keys[c.ID] = p.Setup(c).Key()
		}
		for i := range p.Cases {
			p.Cases[i].TraceID = ""
		}
		return map[string]any{
			"kind":        store.ShareVersion,
			"token":       sh.Token,
			"createdAt":   sh.CreatedAt,
			"createdBy":   sh.CreatedBy,
			"projectName": p.Name,
			"cases":       p.Cases,
			"version":     v,
			"keys":        keys,
		}, nil
	default:
		return nil, store.ErrNotFound
	}
}
