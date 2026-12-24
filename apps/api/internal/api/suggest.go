package api

import (
	"net/http"

	"tracebench/internal/agent"
	"tracebench/internal/project"
)

// suggestCases asks the model for tests the project is missing. It saves nothing and runs
// nothing: a person chooses which ones to keep.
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
