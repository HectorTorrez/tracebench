package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

const judgeSystemPrompt = `You are a strict, objective evaluator for an AI agent test suite.
Evaluate whether the agent's behavior and final reply satisfy the grading criteria.
Respond ONLY with a single JSON object in this exact shape:
{"pass": true, "reason": "One concise sentence explaining why."}
Do not include any other text before or after the JSON object.`

var (
	judgeMu    sync.Mutex
	judgeCache = map[string]Model{}
)

// resolveJudge returns the model that should grade LLM-as-a-judge checks:
// JUDGE_MODEL env var if set, otherwise fallback when it is a real model.
func resolveJudge(ctx context.Context, fallback Model) (Model, error) {
	if name := strings.TrimSpace(os.Getenv("JUDGE_MODEL")); name != "" {
		judgeMu.Lock()
		cached := judgeCache[name]
		judgeMu.Unlock()
		if cached != nil {
			return cached, nil
		}
		m, err := NewModel(ctx, name)
		if err != nil {
			return nil, err
		}
		judgeMu.Lock()
		judgeCache[name] = m
		judgeMu.Unlock()
		return m, nil
	}
	if fallback != nil && !fallback.Simulated() {
		return fallback, nil
	}
	return nil, nil
}

// evaluateJudges runs any LLM-as-a-judge checks on t using JUDGE_MODEL or fallback.
func evaluateJudges(ctx context.Context, fallback Model, setup project.Setup, t *trace.Trace) {
	hasJudge := false
	for _, k := range setup.Case.Checks {
		if k.Kind == project.Judge {
			hasJudge = true
			break
		}
	}
	if !hasJudge {
		return
	}

	judgeModel, err := resolveJudge(ctx, fallback)
	lastSpan := ""
	for i := len(t.Spans) - 1; i >= 0; i-- {
		if t.Spans[i].Kind == trace.KindLLM || t.Spans[i].Kind == trace.KindOther {
			lastSpan = t.Spans[i].ID
			break
		}
	}
	if err != nil || judgeModel == nil {
		msg := "requires a real model or JUDGE_MODEL"
		if err != nil {
			msg = "judge unavailable: " + err.Error()
		}
		for i, k := range setup.Case.Checks {
			if k.Kind == project.Judge && i < len(t.Checks) {
				t.Checks[i] = trace.Check{Label: judgeLabel(k.Text), Pass: false, Got: msg, SpanID: lastSpan}
			}
		}
		return
	}

	transcript := formatTraceForJudge(setup.Case, t)
	for i, k := range setup.Case.Checks {
		if k.Kind != project.Judge || i >= len(t.Checks) {
			continue
		}
		pass, reason := runJudge(ctx, judgeModel, transcript, k.Text)
		c := trace.Check{Label: judgeLabel(k.Text), Pass: pass, Got: reason}
		if !pass {
			c.SpanID = lastSpan
		}
		t.Checks[i] = c
	}
}

func formatTraceForJudge(c project.Case, t *trace.Trace) string {
	var b strings.Builder
	if len(c.History) > 0 {
		b.WriteString("## Prior conversation\n")
		for _, h := range c.History {
			fmt.Fprintf(&b, "%s: %s\n", h.Role, h.Content)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "## User message\n%s\n\n", c.Message)

	var tools []string
	var reply string
	for _, sp := range t.Spans {
		switch sp.Kind {
		case trace.KindTool:
			status := "ok"
			if sp.Status != "ok" {
				status = "error"
			}
			tools = append(tools, fmt.Sprintf("- %s(%s) -> [%s] %s", sp.Name, sp.Input, status, sp.Output))
		case trace.KindLLM:
			var d Decision
			if decode(sp.Output, &d) == nil && d.Reply != "" {
				reply = d.Reply
			}
		case trace.KindAgent, trace.KindOther:
			if sp.Output != "" && reply == "" {
				reply = sp.Output
			}
		}
	}
	if len(tools) > 0 {
		b.WriteString("## Tool calls made\n")
		b.WriteString(strings.Join(tools, "\n"))
		b.WriteString("\n\n")
	}
	if reply == "" {
		reply = "(no final reply)"
	}
	fmt.Fprintf(&b, "## Agent final reply\n%s\n", reply)
	return b.String()
}

func runJudge(ctx context.Context, m Model, transcript, rubric string) (bool, string) {
	userPrompt := fmt.Sprintf("%s\n## Grading criteria\n%s\n\nReturn JSON: {\"pass\": true|false, \"reason\": \"...\"}", transcript, rubric)
	turn, err := m.Next(ctx, project.Setup{}, []Message{
		{Role: "system", Content: judgeSystemPrompt},
		{Role: "user", Content: userPrompt},
	})
	if err != nil {
		return false, "judge error: " + err.Error()
	}
	return parseJudgeVerdict(turn.Reply)
}

func parseJudgeVerdict(raw string) (bool, string) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return false, "judge returned an empty response"
	}
	// Strip optional markdown fences.
	if strings.HasPrefix(text, "```") {
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			text = text[nl+1:]
		}
		text = strings.TrimSuffix(strings.TrimSpace(text), "```")
		text = strings.TrimSpace(text)
	}
	// Extract the JSON object if surrounded by extra text.
	if start, end := strings.IndexByte(text, '{'), strings.LastIndexByte(text, '}'); start >= 0 && end > start {
		text = text[start : end+1]
	}
	var verdict struct {
		Pass   *bool  `json:"pass"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(text), &verdict); err != nil || verdict.Pass == nil {
		return false, "judge returned invalid JSON"
	}
	reason := strings.TrimSpace(verdict.Reason)
	if reason == "" {
		if *verdict.Pass {
			reason = "meets criteria"
		} else {
			reason = "does not meet criteria"
		}
	}
	return *verdict.Pass, reason
}
