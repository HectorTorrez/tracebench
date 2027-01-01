package agent

import (
	"context"
	"errors"
	"slices"
	"strings"

	"tracebench/internal/project"
)

func UsesSession(name string) bool {
	return strings.HasPrefix(name, claudeCodePrefix) ||
		strings.HasPrefix(name, codexPrefix) ||
		strings.HasPrefix(name, antigravityPrefix) ||
		strings.HasPrefix(name, retiredGeminiPrefix) ||
		strings.HasPrefix(name, ollamaPrefix) ||
		strings.HasPrefix(name, openCodePrefix)
}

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
	if m, err := NewAntigravity(ctx, ""); err != nil {
		problems = append(problems, err)
	} else if names, err := m.models(ctx); err != nil || len(names) == 0 {
		problems = append(problems, errors.New("can't tell which models Antigravity CLI has: run agy update"))
	} else {
		for _, name := range names {
			one := &Antigravity{bin: m.bin, model: name, slots: m.slots}
			models[one.Name()] = one
		}
	}
	base := ollamaBaseURL()
	if names, err := ollamaModels(ctx, base); err != nil {
		problems = append(problems, err)
	} else {
		for _, name := range names {
			one := newOllamaModel(base, name)
			models[one.Name()] = one
		}
	}
	if m, err := NewOpenCode(ctx, ""); err != nil {
		problems = append(problems, err)
	} else if names, err := m.models(ctx); err != nil || len(names) == 0 {
		problems = append(problems, errors.New("OpenCode has no models: run opencode auth login"))
	} else {
		for _, name := range names {
			one := &OpenCode{bin: m.bin, model: name, slots: m.slots}
			models[one.Name()] = one
		}
	}
	return models, problems
}

type TurnRequest struct {
	ID       string         `json:"id"`
	Model    string         `json:"model"`
	Tools    []project.Tool `json:"tools,omitempty"`
	Messages []Message      `json:"messages"`
}

type TurnAnswer struct {
	ID    string `json:"id"`
	Turn  Turn   `json:"turn"`
	Error string `json:"error,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

type AgentRequest struct {
	ID      string            `json:"id"`
	URL     string            `json:"url"`
	Key     string            `json:"key,omitempty"`
	Payload map[string]any    `json:"payload"`
	Headers map[string]string `json:"headers,omitempty"`
}

type AgentAnswer struct {
	ID        string `json:"id"`
	Status    int    `json:"status,omitempty"`
	Body      string `json:"body,omitempty"`
	Error     string `json:"error,omitempty"`
	Connected bool   `json:"connected,omitempty"`
	TimedOut  bool   `json:"timedOut,omitempty"`
}

const (
	kindCase        = "case"
	kindUnavailable = "unavailable"
)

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

func (a TurnAnswer) Result() (Turn, error) {
	switch {
	case a.Error == "":
		return a.Turn, nil
	case a.Kind == kindCase:
		return a.Turn, CaseError{a.Error}
	}
	return Turn{}, Unavailable(a.Error)
}

func Unavailable(msg string) error { return unavailable{ModelError{msg}} }

func SessionNames(models map[string]Model) []string {
	names := make([]string, 0, len(models))
	for name := range models {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
