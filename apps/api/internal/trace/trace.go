package trace

import "tracebench/internal/project"

const (
	KindAgent = "agent"
	KindLLM   = "llm"
	KindTool  = "tool"
	KindOther = "other"

	SourceDemo = "demo"
	SourceOTLP = "otlp"
)

type Span struct {
	ID          string            `json:"id"`
	ParentID    string            `json:"parentId"`
	Name        string            `json:"name"`
	Kind        string            `json:"kind"`
	StartMs     float64           `json:"startMs"`
	EndMs       float64           `json:"endMs"`
	Status      string            `json:"status"`
	Input       string            `json:"input"`
	Output      string            `json:"output"`
	TokensIn    int               `json:"tokensIn"`
	TokensOut   int               `json:"tokensOut"`
	CostUSD     float64           `json:"costUsd"`
	CostUnknown bool              `json:"costUnknown,omitempty"`
	Attrs       map[string]string `json:"attrs,omitempty"`
	Inherited   bool              `json:"inherited,omitempty"`
}

type Check struct {
	Kind   string `json:"kind,omitempty"`
	Label  string `json:"label"`
	Pass   bool   `json:"pass"`
	Got    string `json:"got"`
	SpanID string `json:"spanId,omitempty"`
}

type TestedRef struct {
	ProjectID   string `json:"projectId"`
	ProjectName string `json:"projectName"`
	CaseID      string `json:"caseId"`
}

type Trace struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Source      string         `json:"source"`
	Service     string         `json:"service,omitempty"`
	TestedBy    *TestedRef     `json:"testedBy,omitempty"`
	ProjectID   string         `json:"projectId,omitempty"`
	CaseID      string         `json:"caseId,omitempty"`
	PromptID    int64          `json:"promptId,omitempty"`
	PromptText  string         `json:"promptText,omitempty"`
	Model       string         `json:"model,omitempty"`
	Setup       *project.Setup `json:"setup,omitempty"`
	SetupKey    string         `json:"setupKey,omitempty"`
	Attempt     int            `json:"attempt,omitempty"`
	ForkedFrom  string         `json:"forkedFrom,omitempty"`
	ForkSpan    string         `json:"forkSpan,omitempty"`
	CreatedAt   int64          `json:"createdAt"`
	DurationMs  float64        `json:"durationMs"`
	TokensIn    int            `json:"tokensIn"`
	TokensOut   int            `json:"tokensOut"`
	CostUSD     float64        `json:"costUsd"`
	CostUnknown bool           `json:"costUnknown,omitempty"`
	SpanCount   int            `json:"spanCount"`
	Status      string         `json:"status"`
	Checks      []Check        `json:"checks"`
	Spans       []Span         `json:"spans,omitempty"`
}

func (t *Trace) Passed() bool {
	for _, c := range t.Checks {
		if !c.Pass {
			return false
		}
	}
	return len(t.Checks) > 0
}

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

func (t *Trace) Summarize() {
	t.SpanCount, t.TokensIn, t.TokensOut, t.CostUSD, t.CostUnknown, t.Status = len(t.Spans), 0, 0, 0, false, "ok"
	if len(t.Spans) == 0 {
		return
	}
	first, last := t.Spans[0].StartMs, t.Spans[0].EndMs
	for _, s := range t.Spans {
		first, last = min(first, s.StartMs), max(last, s.EndMs)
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
