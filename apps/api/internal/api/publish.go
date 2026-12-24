package api

import (
	"cmp"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

type publishRequest struct {
	Project     project.Project `json:"project"`
	Prompt      string          `json:"prompt"`
	Traces      []*trace.Trace  `json:"traces"`
	Meta        *store.RunMeta  `json:"meta,omitempty"`
	CreateShare bool            `json:"createShare,omitempty"`
}

// publishCI saves a CLI/CI run (project definition, prompt version, all case traces, and
// Git/PR metadata) into the target workspace, creating or updating the project by name.
func (s *Server) publishCI(r *http.Request) (any, error) {
	ownerID, err := s.namespaceFromBearer(r.Context(), r)
	if err != nil {
		return nil, err
	}
	var in publishRequest
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	in.Project.Prompt = cmp.Or(strings.TrimSpace(in.Prompt), strings.TrimSpace(in.Project.Prompt))
	if err := in.Project.Clean(); err != nil {
		return nil, httpError{http.StatusBadRequest, err.Error()}
	}
	if len(in.Traces) == 0 {
		return nil, httpError{http.StatusBadRequest, "publish requires at least one trace"}
	}

	if err := s.validAgent(in.Project); err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, c := range in.Project.Cases {
		known[c.ID] = true
	}
	for _, t := range in.Traces {
		if t == nil || !known[t.CaseID] {
			return nil, httpError{http.StatusBadRequest, "every trace must belong to a case of the project"}
		}
	}

	// The token stands for its owner, with the same limits as in the browser.
	r = withOwner(r, ownerID)
	st := s.data(r)
	if err := st.Room(r.Context()); err != nil {
		return nil, err
	}
	if err := s.spend(r, "publish", 1, runsPerHour); err != nil {
		return nil, err
	}
	existing, err := st.Projects(r.Context())
	if err != nil {
		return nil, err
	}
	var target *project.Project
	for i := range existing {
		if existing[i].Name == in.Project.Name {
			target = &existing[i]
			break
		}
	}
	var saved project.Project
	if target == nil {
		if err := s.roomForProject(r); err != nil {
			return nil, err
		}
		p := in.Project
		p.ID, p.CreatedAt = agent.NewID(6), time.Now().UnixMilli()
		saved, err = st.AddProject(r.Context(), p)
		if err != nil {
			return nil, err
		}
	} else {
		saved, err = st.UpdateProject(r.Context(), target.ID, func(p *project.Project) error {
			in.Project.ID, in.Project.CreatedAt = p.ID, p.CreatedAt
			*p = in.Project
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	// Give every published trace a fresh server ID and normalize project linkage.
	now := time.Now().UnixMilli()
	passedByCase := map[string]bool{}
	for _, t := range in.Traces {
		t.ID = agent.NewID(16)
		t.Source = trace.SourceDemo
		t.ProjectID = saved.ID
		if t.CreatedAt == 0 {
			t.CreatedAt = now
		}
		t.Summarize()
		if prev, seen := passedByCase[t.CaseID]; seen {
			passedByCase[t.CaseID] = prev && t.Passed()
		} else {
			passedByCase[t.CaseID] = t.Passed()
		}
	}

	meta := in.Meta
	if meta == nil {
		meta = &store.RunMeta{Source: "ci"}
	} else if meta.Source == "" {
		meta.Source = "ci"
	}

	v, err := st.AddVersionWithMeta(r.Context(), saved.ID, saved.Prompt, in.Traces, meta)
	if err != nil {
		return nil, err
	}

	passed, failed := 0, 0
	for _, ok := range passedByCase {
		if ok {
			passed++
		} else {
			failed++
		}
	}

	out := map[string]any{
		"projectId":   saved.ID,
		"projectName": saved.Name,
		"version":     v.N,
		"versionId":   v.ID,
		"url":         "/projects/" + saved.ID,
		"passed":      passed,
		"failed":      failed,
		"total":       passed + failed,
	}
	if in.CreateShare {
		if sh, serr := st.CreateShare(r.Context(), store.ShareVersion, strconv.FormatInt(v.ID, 10), saved.ID, meta.Author); serr == nil {
			out["shareToken"] = sh.Token
			out["shareUrl"] = "/share/" + sh.Token
		}
	}
	return out, nil
}
