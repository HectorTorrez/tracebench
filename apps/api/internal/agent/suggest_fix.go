package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

type PromptFix struct {
	Prompt  string `json:"prompt"`
	Summary string `json:"summary"`
}

func SuggestFix(ctx context.Context, m Model, p project.Project, failing []trace.Trace, passingTitles []string, lang string) (PromptFix, error) {
	if m == nil || m.Simulated() {
		return PromptFix{}, ErrSuggestNeedsModel
	}
	if len(failing) == 0 {
		return PromptFix{}, errors.New("there are no failing tests in the latest version")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Current system prompt\n%s\n\n", p.Prompt)
	b.WriteString("## Failing tests\n")
	byID := map[string]project.Case{}
	for _, c := range p.Cases {
		byID[c.ID] = c
	}
	for i, t := range failing {
		if i >= 12 {
			break
		}
		c := byID[t.CaseID]
		fmt.Fprintf(&b, "### %s\nUser message: %s\n", c.Title, c.Message)
		if c.Expect != "" {
			fmt.Fprintf(&b, "Expected: %s\n", c.Expect)
		}
		for _, ch := range t.Checks {
			if !ch.Pass {
				fmt.Fprintf(&b, "- Failed check: %s (got: %s)\n", ch.Label, ch.Got)
			}
		}
		b.WriteString("\n")
	}
	if len(passingTitles) > 0 {
		b.WriteString("## Passing tests that must keep passing\n")
		for i, title := range passingTitles {
			if i >= 30 {
				break
			}
			fmt.Fprintf(&b, "- %s\n", title)
		}
		b.WriteString("\n")
	}
	langNote := "Write the summary in English."
	if lang == project.Spanish {
		langNote = "Write the summary in Spanish. Keep the prompt in the same language as the current prompt."
	}
	system := `You are a senior AI prompt engineer. Given an agent's current system prompt and failing regression tests, produce a minimal, targeted revised system prompt that fixes the failures without breaking passing tests. ` + langNote + ` Respond ONLY with a JSON object: {"prompt": "<full revised system prompt>", "summary": "<1-2 concise sentences explaining what changed>"}.`
	turn, err := m.Next(ctx, project.Setup{}, []Message{
		{Role: "system", Content: system},
		{Role: "user", Content: b.String()},
	})
	if err != nil {
		return PromptFix{}, err
	}
	raw := jsonObject(strings.TrimSpace(turn.Reply))
	var out PromptFix
	if err := json.Unmarshal([]byte(raw), &out); err != nil || strings.TrimSpace(out.Prompt) == "" {
		return PromptFix{}, errors.New("the model did not return a valid prompt suggestion")
	}
	out.Prompt = strings.TrimSpace(out.Prompt)
	out.Summary = strings.TrimSpace(out.Summary)
	return out, nil
}
