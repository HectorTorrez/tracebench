// Package agent runs a project's cases and records every step as a span.
package agent

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

const (
	maxTurns = 10
	// Illustrative prices per token. The simulated model is free; these make cost visible.
	simPriceIn  = 3.0 / 1e6
	simPriceOut = 15.0 / 1e6
)

var (
	ErrNotForkable    = errors.New("only model steps can be forked")
	ErrNoTraceContent = errors.New("this trace doesn't include the messages needed to fork it")
	ErrOtherModel     = errors.New("this run used another model, so a fork wouldn't show what the prompt changed: run the cases again with the current one")
	ErrNeedsModel     = errors.New("the simulated model only knows the two examples: use a real model or connect your own agent")
)

func NewID(bytes int) string {
	b := make([]byte, bytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// recorded is a model turn of an earlier run and the tool call it led to, replayed
// verbatim when forking.
type recorded struct {
	system string
	turn   Turn
	tool   trace.Span
}

// Run executes a case from scratch.
func Run(ctx context.Context, m Model, prompt string, s project.Setup) (*trace.Trace, error) {
	return run(ctx, m, prompt, s, nil)
}

// Fork replays parent up to (not including) the model turn spanID, then lets the
// model continue under a new prompt. Tool results from before the fork stay as they
// happened, and the rest runs with the tools and case the parent had.
func Fork(ctx context.Context, m Model, parent *trace.Trace, spanID, prompt string) (*trace.Trace, error) {
	if parent.Source == trace.SourceOTLP {
		return forkReceived(ctx, m, parent, spanID, prompt)
	}
	if parent.Setup == nil || parent.Source != trace.SourceDemo || parent.Setup.AgentURL != "" {
		return nil, ErrNotForkable
	}
	// Runs saved before traces recorded their model were all simulated.
	if cmp.Or(parent.Model, SimModel{}.Name()) != m.Name() {
		return nil, ErrOtherModel
	}
	var prefix []recorded
	for _, s := range parent.Spans {
		if s.Kind == trace.KindTool && len(prefix) > 0 {
			prefix[len(prefix)-1].tool = s
		}
		if s.Kind != trace.KindLLM {
			continue
		}
		if s.ID == spanID {
			t, err := run(ctx, m, prompt, *parent.Setup, prefix)
			if err != nil {
				return nil, err
			}
			t.ProjectID, t.ForkedFrom, t.ForkSpan = parent.ProjectID, parent.ID, spanID
			return t, nil
		}
		var d Decision
		var in []Message
		if err := decode(s.Output, &d); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(s.Input), &in); err != nil {
			return nil, err
		}
		if len(in) == 0 {
			return nil, ErrNotForkable
		}
		prefix = append(prefix, recorded{system: in[0].Content, turn: Turn{Decision: d, Model: s.Name, LatencyMs: s.EndMs - s.StartMs,
			TokensIn: s.TokensIn, TokensOut: s.TokensOut, CostUSD: s.CostUSD, CostUnknown: s.CostUnknown}})
	}
	return nil, ErrNotForkable
}

func run(ctx context.Context, m Model, prompt string, setup project.Setup, prefix []recorded) (*trace.Trace, error) {
	c := setup.Case
	msgs := make([]Message, 0, len(c.History)+2)
	msgs = append(msgs, Message{Role: "system", Content: prompt})
	for _, h := range c.History {
		msgs = append(msgs, Message{Role: h.Role, Content: h.Content})
	}
	msgs = append(msgs, Message{Role: "user", Content: c.Message})
	root := trace.Span{ID: NewID(8), Name: "agent", Kind: trace.KindAgent, Status: "ok", Input: c.Message}
	t := newTrace(prompt, setup, m.Name())
	var spans []trace.Span
	worked := answered(ctx)
	lastTurn, stopped := "", fmt.Sprintf("the run stopped after %d steps without a reply", maxTurns)
	clock := 4.0

	for i := range len(prefix) + maxTurns {
		inherited := i < len(prefix)
		var turn Turn
		if inherited {
			msgs[0].Content = prefix[i].system
			turn = prefix[i].turn
		} else {
			msgs[0].Content = prompt
			var err error
			if turn, err = m.Next(ctx, setup, msgs); err != nil {
				if ctx.Err() != nil {
					return nil, err
				}
				reason, one := caseReason(err, worked.Load())
				if !one {
					return nil, err
				}
				turn.Model = cmp.Or(turn.Model, m.Name())
				turn.Decision = Decision{Thought: strings.TrimSpace(turn.Thought + "\n\n" + reason), Stopped: reason}
			} else {
				worked.Store(true)
			}
		}

		d, out := turn.Decision, toJSON(turn.Decision)
		s := trace.Span{ID: NewID(8), ParentID: root.ID, Name: turn.Model, Kind: trace.KindLLM, Status: "ok",
			StartMs: clock, EndMs: clock + turn.LatencyMs,
			Input: toJSON(msgs), Output: out, TokensIn: turn.TokensIn, TokensOut: turn.TokensOut, CostUSD: turn.CostUSD, CostUnknown: turn.CostUnknown,
			Inherited: inherited}
		if d.Stopped != "" {
			s.Status = "error"
		}
		lastTurn = s.ID
		clock = s.EndMs + 3
		spans = append(spans, s)
		msgs = append(msgs, Message{Role: "assistant", Content: out, native: turn.native})

		if d.Call == nil {
			root.Output, stopped = cmp.Or(d.Reply, d.Stopped), d.Stopped
			break
		}
		ts := trace.Span{ID: NewID(8), ParentID: root.ID, Name: d.Call.Name, Kind: trace.KindTool, Status: "ok",
			StartMs: clock, Input: toJSON(d.Call.Args), Inherited: inherited}
		if inherited {
			old := prefix[i].tool
			ts.EndMs, ts.Status, ts.Output = clock+old.EndMs-old.StartMs, old.Status, old.Output
		} else {
			began := time.Now()
			var err error
			if tool, ok := setup.Tool(d.Call.Name); ok {
				ts.Output, err = tool.Call(d.Call.Args)
			} else {
				err = fmt.Errorf("unknown tool %q", d.Call.Name)
			}
			if err != nil {
				ts.Status, ts.Output = "error", err.Error()
			}
			took := float64(time.Since(began).Microseconds()) / 1000
			if m.Simulated() {
				took = 60 + jitter(d.Call.Name+c.ID, 320)
			}
			ts.EndMs = clock + took
		}
		clock = ts.EndMs + 3
		spans = append(spans, ts)
		msgs = append(msgs, Message{Role: "tool", Name: d.Call.Name, Content: ts.Output, Error: ts.Status == "error"})
	}

	root.EndMs = clock
	t.Spans = append([]trace.Span{root}, spans...)
	t.Checks = evaluate(setup, spans)
	if stopped != "" {
		unfinished(t.Checks, stopped, lastTurn)
		if root.Output == "" { // the step limit: no turn says why
			t.Spans = append(t.Spans, closing(root.ID, stopped, clock, clock))
			t.Spans[0].Output = stopped
		}
	} else {
		evaluateJudges(ctx, m, setup, t)
	}
	t.Summarize()
	return t, nil
}

// jitter makes simulated latencies vary between steps but stay equal between runs.
func jitter(seed string, spread uint32) float64 {
	h := fnv.New32a()
	h.Write([]byte(seed))
	return float64(h.Sum32() % spread)
}
