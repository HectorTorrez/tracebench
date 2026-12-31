package agent

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

type CaseError struct{ Msg string }

func (e CaseError) Error() string { return e.Msg }

type unavailable struct{ ModelError }

func (e unavailable) Unwrap() error { return e.ModelError }

type batchKey struct{}

func WithBatch(ctx context.Context) context.Context {
	return context.WithValue(ctx, batchKey{}, new(atomic.Bool))
}

func answered(ctx context.Context) *atomic.Bool {
	if b, ok := ctx.Value(batchKey{}).(*atomic.Bool); ok {
		return b
	}
	return new(atomic.Bool)
}

func caseReason(err error, worked bool) (string, bool) {
	var ce CaseError
	if errors.As(err, &ce) {
		return ce.Msg, true
	}
	var un unavailable
	if worked && errors.As(err, &un) {
		return un.Msg, true
	}
	return "", false
}

func newTrace(prompt string, setup project.Setup, model string) *trace.Trace {
	c := setup.Case
	return &trace.Trace{ID: NewID(16), Name: c.Title, Source: trace.SourceDemo, CaseID: c.ID, PromptText: prompt, Model: model,
		Setup: &setup, SetupKey: setup.Key(), CreatedAt: time.Now().UnixMilli()}
}

func FailedRun(prompt string, setup project.Setup, model string, err error) *trace.Trace {
	reason := "something went wrong on the server"
	var ce CaseError
	var me ModelError
	switch {
	case errors.As(err, &ce):
		reason = ce.Msg
	case errors.As(err, &me):
		reason = me.Msg
	}
	t := newTrace(prompt, setup, model)
	failed(t, reason, 0)
	return t
}

func failed(t *trace.Trace, reason string, took float64) {
	root := trace.Span{ID: NewID(8), Name: "agent", Kind: trace.KindAgent, Status: "ok", Input: t.Setup.Case.Message, Output: reason, EndMs: took}
	end := closing(root.ID, reason, 0, took)
	t.Spans = []trace.Span{root, end}
	t.Checks = score(*t.Setup, nil, end.ID, "")
	for i := range t.Checks {
		t.Checks[i].Pass, t.Checks[i].Got, t.Checks[i].SpanID = false, reason, end.ID
	}
	t.Summarize()
}

func closing(parent, reason string, start, end float64) trace.Span {
	return trace.Span{ID: NewID(8), ParentID: parent, Name: "reply", Kind: trace.KindOther, Status: "error", StartMs: start, EndMs: end, Output: reason}
}

func unfinished(checks []trace.Check, reason, spanID string) {
	for i := range checks {
		if c := &checks[i]; c.Pass {
			c.Pass, c.Got, c.SpanID = false, reason, spanID
		}
	}
}
