package agent

import (
	"context"
	"errors"
	"slices"
	"strings"

	"tracebench/internal/project"
)

// UsesSession tells whether a model runs with the plan of whoever is signed in on a machine,
// not with an API key.
func UsesSession(name string) bool {
	return strings.HasPrefix(name, claudeCodePrefix) || strings.HasPrefix(name, codexPrefix)
}

// Sessions finds the models that this machine can use with its own plans, by name, and why
// the others can't be used.
func Sessions(ctx context.Context) (models map[string]Model, problems []error) {
	models = map[string]Model{}
	if m, err := NewClaudeCode(ctx, ""); err != nil {
		problems = append(problems, err)
	} else {
		for _, name := range ClaudeModels() {
			one := &ClaudeCode{bin: m.bin, model: name, slots: m.slots}
			models[one.Name()] = one
		}
	}
	if m, err := NewCodex(ctx, ""); err != nil {
		problems = append(problems, err)
	} else if names, err := m.models(ctx); err != nil || len(names) == 0 {
		problems = append(problems, errors.New("can't tell which models Codex has: update it"))
	} else {
		for _, name := range names {
			one := &Codex{bin: m.bin, model: name, slots: m.slots}
			models[one.Name()] = one
		}
	}
	return models, problems
}

// TurnRequest is a model turn that another machine must take.
type TurnRequest struct {
	ID       string         `json:"id"`
	Model    string         `json:"model"`
	Tools    []project.Tool `json:"tools,omitempty"`
	Messages []Message      `json:"messages"`
}

// TurnAnswer is what came out of a TurnRequest.
type TurnAnswer struct {
	ID    string `json:"id"`
	Turn  Turn   `json:"turn"`
	Error string `json:"error,omitempty"`
	Kind  string `json:"kind,omitempty"` // of the error
}

const (
	kindCase        = "case"
	kindUnavailable = "unavailable"
)

// Take runs the turn on one of the models of this machine.
func (r TurnRequest) Take(ctx context.Context, models map[string]Model) TurnAnswer {
	out := TurnAnswer{ID: r.ID}
	m := models[r.Model]
	if m == nil || len(r.Messages) < 2 {
		out.Error, out.Kind = "the connected computer can't use this model", kindUnavailable
		return out
	}
	turn, err := m.Next(ctx, project.Setup{Tools: r.Tools}, r.Messages)
	out.Turn = turn
	var one CaseError
	switch {
	case errors.As(err, &one):
		out.Error, out.Kind = one.Error(), kindCase
	case err != nil:
		out.Error, out.Kind = err.Error(), kindUnavailable
	}
	return out
}

// Result is what Next returned on the other machine.
func (a TurnAnswer) Result() (Turn, error) {
	switch {
	case a.Error == "":
		return a.Turn, nil
	case a.Kind == kindCase:
		return a.Turn, CaseError{a.Error}
	}
	return Turn{}, Unavailable(a.Error)
}

// Unavailable is a failure of a model that may not last.
func Unavailable(msg string) error { return unavailable{ModelError{msg}} }

// SessionNames sorts the names of the models found.
func SessionNames(models map[string]Model) []string {
	names := make([]string, 0, len(models))
	for name := range models {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
