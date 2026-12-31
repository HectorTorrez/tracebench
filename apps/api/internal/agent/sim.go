package agent

import (
	"context"

	"tracebench/internal/project"
)

type SimModel struct{}

func (SimModel) Name() string    { return "sim-1 (simulated)" }
func (SimModel) Simulated() bool { return true }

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
