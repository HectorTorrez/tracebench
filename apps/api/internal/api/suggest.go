package api

import (
	"net/http"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/trace"
)

func (s *Server) suggestCases(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	p, err := s.data(r).Project(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if blank(p.Prompt) {
		return nil, httpError{http.StatusUnprocessableEntity, "write the agent's prompt first: the suggestions come from its rules"}
	}
	room := project.MaxCases - len(p.Cases)
	if room <= 0 {
		return nil, httpError{http.StatusUnprocessableEntity, "the project has no room for more tests"}
	}
	model, err := s.modelFor(r)
	if err != nil {
		return nil, err
	}
	if model.Simulated() {
		return nil, agent.ErrSuggestNeedsModel
	}
	if err := s.spend(r, "runs", 1, runsPerHour); err != nil {
		return nil, err
	}
	list, err := agent.Suggest(r.Context(), model, p, room, s.lang(r))
	if err != nil {
		return nil, err
	}
	return map[string]any{"suggestions": list}, nil
}

func (s *Server) suggestFix(r *http.Request) (any, error) {
	var in struct {
		Prompt string `json:"prompt"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	st := s.data(r)
	p, err := st.Project(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if in.Prompt != "" {
		p.Prompt = in.Prompt
	}
	if blank(p.Prompt) {
		return nil, httpError{http.StatusUnprocessableEntity, "write the agent's prompt first: the suggestions come from its rules"}
	}
	prompts, err := st.Prompts(r.Context(), p.ID)
	if err != nil {
		return nil, err
	}
	if len(prompts) == 0 {
		return nil, httpError{http.StatusUnprocessableEntity, "run the tests first to see what is failing"}
	}
	latest := prompts[len(prompts)-1]
	runs, err := st.VersionTraces(r.Context(), p.ID, latest.ID)
	if err != nil {
		return nil, err
	}
	byCase := map[string]trace.Trace{}
	for _, t := range runs {
		if prev, ok := byCase[t.CaseID]; !ok || !t.Passed() && prev.Passed() {
			byCase[t.CaseID] = t
		}
	}
	var failing []trace.Trace
	var passingTitles []string
	for _, c := range p.Cases {
		t, ok := byCase[c.ID]
		if !ok {
			continue
		}
		if t.Passed() {
			passingTitles = append(passingTitles, c.Title)
		} else {
			failing = append(failing, t)
		}
	}
	if len(failing) == 0 {
		return nil, httpError{http.StatusUnprocessableEntity, "there are no failing tests in the latest version"}
	}
	model, err := s.modelFor(r)
	if err != nil {
		return nil, err
	}
	if model.Simulated() {
		return nil, agent.ErrSuggestNeedsModel
	}
	if err := s.spend(r, "runs", 1, runsPerHour); err != nil {
		return nil, err
	}
	return agent.SuggestFix(r.Context(), model, p, failing, passingTitles, s.lang(r))
}
