package agent

import (
	"context"

	"tracebench/internal/project"
)

// SimModel is a deterministic stand-in for an LLM. It decides only from the
// messages it receives, so editing the prompt or forking mid-run really changes its path.
// It was written for the two example projects and can't run others.
type SimModel struct{}

func (SimModel) Name() string    { return "sim-1 (simulated)" }
func (SimModel) Simulated() bool { return true }

// Next estimates latency, tokens and cost from the length of the messages.
func (m SimModel) Next(_ context.Context, setup project.Setup, msgs []Message) (Turn, error) {
	var d Decision
	switch setup.Example {
	case project.Refunds:
		d = decideRefund(msgs)
	case project.Appointments:
		d = decideAppointment(msgs)
	default:
		return Turn{}, ErrNeedsModel
	}
	out := toJSON(d)
	tokIn, tokOut := len(toJSON(msgs))/4, len(out)/4
	return Turn{Decision: d, Model: m.Name(), TokensIn: tokIn, TokensOut: tokOut,
		LatencyMs: 260 + float64(tokOut)*11 + jitter(out, 140),
		CostUSD:   float64(tokIn)*simPriceIn + float64(tokOut)*simPriceOut}, nil
}
