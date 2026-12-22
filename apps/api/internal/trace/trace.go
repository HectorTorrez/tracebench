// Package trace holds the types shared by the agent, the store and the API.
package trace

import "tracebench/internal/project"

const (
	KindAgent = "agent"
	KindLLM   = "llm"
	KindTool  = "tool"
	KindOther = "other"

	SourceDemo = "demo" // a project run
	SourceOTLP = "otlp"
)

type Span struct {
	ID        string  `json:"id"`
	ParentID  string  `json:"parentId"`
	Name      string  `json:"name"`
	Kind      string  `json:"kind"`
	StartMs   float64 `json:"startMs"` // relative to the trace start once loaded
	EndMs     float64 `json:"endMs"`
	Status    string  `json:"status"` // ok | error
	Input     string  `json:"input"`
	Output    string  `json:"output"`
	TokensIn  int     `json:"tokensIn"`
	TokensOut int     `json:"tokensOut"`
	CostUSD   float64 `json:"costUsd"`
	// CostUnknown means that the real cost is CostUSD plus something nobody reported.
	CostUnknown bool              `json:"costUnknown,omitempty"`
	Attrs       map[string]string `json:"attrs,omitempty"`
	// Inherited marks spans replayed from the trace this one was forked from.
	Inherited bool `json:"inherited,omitempty"`
}

// Check is one check of a case, evaluated against a finished run.
type Check struct {
	Label  string `json:"label"`
	Pass   bool   `json:"pass"`
	Got    string `json:"got"`
	SpanID string `json:"spanId,omitempty"` // the span to blame when it failed
}

type Trace struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Source     string         `json:"source"`
	ProjectID  string         `json:"projectId,omitempty"`
	CaseID     string         `json:"caseId,omitempty"`
	PromptID   int64          `json:"promptId,omitempty"`
	PromptText string         `json:"promptText,omitempty"`
	Model      string         `json:"model,omitempty"` // project runs only; empty in old simulated runs
	Setup      *project.Setup `json:"setup,omitempty"`
	SetupKey   string         `json:"setupKey,omitempty"`
	Attempt    int            `json:"attempt,omitempty"` // from 1, when the version ran each case several times
	ForkedFrom string         `json:"forkedFrom,omitempty"`
	ForkSpan   string         `json:"forkSpan,omitempty"`
	CreatedAt  int64          `json:"createdAt"` // unix ms
	DurationMs float64        `json:"durationMs"`
	TokensIn   int            `json:"tokensIn"`
	TokensOut  int            `json:"tokensOut"`
	CostUSD    float64        `json:"costUsd"`
	// CostUnknown means that some model call has no known price, so CostUSD falls short.
	CostUnknown bool    `json:"costUnknown,omitempty"`
	SpanCount   int     `json:"spanCount"`
	Status      string  `json:"status"`
	Checks      []Check `json:"checks"`
	Spans       []Span  `json:"spans,omitempty"`
}

// Passed reports whether every check passed. A trace without checks was not evaluated.
func (t *Trace) Passed() bool {
	for _, c := range t.Checks {
		if !c.Pass {
			return false
		}
	}
	return len(t.Checks) > 0
}

// FillSetup completes runs saved before projects existed: they all used the refund
// store as it is in the example.
func (t *Trace) FillSetup() {
	if t.Setup != nil || t.ProjectID != project.Refunds {
		return
	}
	e, _ := project.FindExample(project.Refunds, project.English)
	for _, c := range e.Cases {
		if c.ID == t.CaseID {
			s := e.Setup(c)
			t.Setup, t.SetupKey = &s, s.Key()
		}
	}
}

// Summarize derives the trace totals from its spans.
func (t *Trace) Summarize() {
	t.SpanCount, t.TokensIn, t.TokensOut, t.CostUSD, t.CostUnknown, t.Status = len(t.Spans), 0, 0, 0, false, "ok"
	if len(t.Spans) == 0 {
		return
	}
	first, last := t.Spans[0].StartMs, t.Spans[0].EndMs
	for _, s := range t.Spans {
		first, last = min(first, s.StartMs), max(last, s.EndMs)
		// Only model calls count: frameworks often repeat the total on the agent span.
		if s.Kind == KindLLM {
			t.TokensIn += s.TokensIn
			t.TokensOut += s.TokensOut
			t.CostUSD += s.CostUSD
			t.CostUnknown = t.CostUnknown || s.CostUnknown
		}
		if s.Status == "error" {
			t.Status = "error"
		}
	}
	t.DurationMs = last - first
}
