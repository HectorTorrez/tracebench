package agent

import (
	"context"
	"strings"
	"testing"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

type stubModel struct {
	name      string
	simulated bool
	reply     func(msgs []Message) Turn
}

func (s stubModel) Name() string    { return s.name }
func (s stubModel) Simulated() bool { return s.simulated }
func (s stubModel) Next(_ context.Context, _ project.Setup, msgs []Message) (Turn, error) {
	return s.reply(msgs), nil
}

func TestAdvancedChecksAndBudgets(t *testing.T) {
	setup := project.Setup{
		Tools: []project.Tool{
			{Name: "verify", Params: []project.Param{{Name: "id", Type: "string"}}},
			{Name: "refund", Params: []project.Param{{Name: "id", Type: "string"}}},
		},
		Case: project.Case{
			ID:      "c1",
			Title:   "Order and budgets",
			Message: "Refund #1042",
			Checks: []project.Check{
				{Kind: project.CalledBefore, Tool: "verify", Before: "refund"},
				{Kind: project.ReplyMatches, Text: `(?i)refunded\s+\$64`},
				{Kind: project.MaxSteps, Max: 3},
				{Kind: project.MaxLatencyMs, Max: 500},
				{Kind: project.MaxCostUSD, Max: 0.05},
			},
		},
	}

	spans := []trace.Span{
		{ID: "l1", Kind: trace.KindLLM, StartMs: 0, EndMs: 100, CostUSD: 0.01, Output: toJSON(Decision{Call: &Call{Name: "verify", Args: map[string]any{"id": "1042"}}})},
		{ID: "t1", Kind: trace.KindTool, Name: "verify", Status: "ok", StartMs: 100, EndMs: 150, Input: `{"id":"1042"}`, Output: `{"ok":true}`},
		{ID: "l2", Kind: trace.KindLLM, StartMs: 150, EndMs: 250, CostUSD: 0.01, Output: toJSON(Decision{Call: &Call{Name: "refund", Args: map[string]any{"id": "1042"}}})},
		{ID: "t2", Kind: trace.KindTool, Name: "refund", Status: "ok", StartMs: 250, EndMs: 300, Input: `{"id":"1042"}`, Output: `{"ok":true}`},
		{ID: "l3", Kind: trace.KindLLM, StartMs: 300, EndMs: 400, CostUSD: 0.01, Output: toJSON(Decision{Reply: "Done! Refunded $64 for order 1042."})},
	}

	checks := evaluate(setup, spans)
	for _, c := range checks {
		if !c.Pass {
			t.Errorf("expected check %q to pass, got %q", c.Label, c.Got)
		}
	}

	// Reversed tool order + exceeded budgets must fail with clear reasons.
	badSpans := []trace.Span{
		{ID: "l1", Kind: trace.KindLLM, StartMs: 0, EndMs: 300, CostUSD: 0.04, Output: toJSON(Decision{Call: &Call{Name: "refund", Args: map[string]any{"id": "1042"}}})},
		{ID: "t1", Kind: trace.KindTool, Name: "refund", Status: "ok", StartMs: 300, EndMs: 400, Input: `{"id":"1042"}`, Output: `{"ok":true}`},
		{ID: "l2", Kind: trace.KindLLM, StartMs: 400, EndMs: 700, CostUSD: 0.04, Output: toJSON(Decision{Call: &Call{Name: "verify", Args: map[string]any{"id": "1042"}}})},
		{ID: "t2", Kind: trace.KindTool, Name: "verify", Status: "ok", StartMs: 700, EndMs: 800, Input: `{"id":"1042"}`, Output: `{"ok":true}`},
		{ID: "l3", Kind: trace.KindLLM, StartMs: 800, EndMs: 900, CostUSD: 0.01, Output: toJSON(Decision{Reply: "All set!"})},
	}
	badChecks := evaluate(setup, badSpans)
	if badChecks[0].Pass || !strings.Contains(badChecks[0].Got, "refund was called before verify") {
		t.Fatalf("expected order failure, got %+v", badChecks[0])
	}
	if badChecks[1].Pass {
		t.Fatalf("expected regex failure, got %+v", badChecks[1])
	}
	if badChecks[3].Pass {
		t.Fatalf("expected latency failure, got %+v", badChecks[3])
	}
	if badChecks[4].Pass {
		t.Fatalf("expected cost failure, got %+v", badChecks[4])
	}
}

func TestLLMJudgeEvaluationAndMultiTurn(t *testing.T) {
	var seenMsgs []Message
	m := stubModel{
		name:      "stub-real",
		simulated: false,
		reply: func(msgs []Message) Turn {
			if strings.Contains(msgs[0].Content, "strict, objective evaluator") {
				return Turn{Model: "stub-real", Decision: Decision{Reply: "```json\n{\"pass\": true, \"reason\": \"Politely confirmed the follow-up.\"}\n```"}}
			}
			seenMsgs = msgs
			return Turn{Model: "stub-real", Decision: Decision{Reply: "Yes, your order 1042 is still covered."}}
		},
	}
	setup := project.Setup{
		Case: project.Case{
			ID:    "mt1",
			Title: "Follow-up question",
			History: []project.ChatMessage{
				{Role: "user", Content: "My order is 1042."},
				{Role: "assistant", Content: "Got it, how can I help with order 1042?"},
			},
			Message: "Is it still covered?",
			Checks: []project.Check{
				{Kind: project.Replies},
				{Kind: project.Judge, Text: "Politely confirms coverage based on prior turn."},
			},
		},
	}
	tr, err := Run(context.Background(), m, "Be helpful.", setup)
	if err != nil {
		t.Fatal(err)
	}
	if len(seenMsgs) != 4 || seenMsgs[1].Role != "user" || seenMsgs[2].Role != "assistant" || seenMsgs[3].Content != "Is it still covered?" {
		t.Fatalf("multi-turn history not passed to model: %+v", seenMsgs)
	}
	if !tr.Passed() {
		t.Fatalf("expected trace with judge to pass, got %+v", tr.Checks)
	}
	if tr.Checks[1].Got != "Politely confirmed the follow-up." {
		t.Fatalf("unexpected judge reason: %+v", tr.Checks[1])
	}
}
