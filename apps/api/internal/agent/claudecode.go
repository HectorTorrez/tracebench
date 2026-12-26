package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tracebench/internal/project"
)

const (
	claudeCodePrefix = "claude-code/"
	sessionTimeout   = 5 * time.Minute
	// Each turn is a process of its own, and the cases of a version start together.
	sessionAtOnce = 4
)

// ClaudeCode asks the Claude Code installed on this machine, with the session its user
// already has, so it needs no API key. It gets no tools, settings or memory of its own:
// only text goes in and out, and TraceBench answers the tools as with any other model.
type ClaudeCode struct {
	bin, model string
	slots      chan struct{}
}

// NewClaudeCode checks that Claude Code is installed and has a session, which is free. A
// wrong model is reported when it is used.
func NewClaudeCode(ctx context.Context, model string) (*ClaudeCode, error) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		return nil, errors.New("Claude Code is not on this machine: install it, and check that the claude command works")
	}
	m := &ClaudeCode{bin: bin, model: model, slots: make(chan struct{}, sessionAtOnce)}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := m.command(ctx, "auth", "status").Output()
	var status struct{ LoggedIn *bool }
	if json.Unmarshal(out, &status) != nil || status.LoggedIn == nil {
		return nil, fmt.Errorf("can't tell whether Claude Code has a session: update it, or run claude auth status (%w)", cmp.Or(err, errors.New("unknown answer")))
	}
	if !*status.LoggedIn {
		return nil, errors.New("Claude Code has no session: run claude auth login")
	}
	return m, nil
}

func (m *ClaudeCode) Name() string    { return claudeCodePrefix + m.model }
func (m *ClaudeCode) Simulated() bool { return false }

func (m *ClaudeCode) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.bin, args...)
	cmd.Dir = os.TempDir() // away from any project's CLAUDE.md
	cmd.WaitDelay = 5 * time.Second
	// With a key in the environment, Claude Code would charge it instead of using the session.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "ANTHROPIC_API_KEY=") })
	return cmd
}

func (m *ClaudeCode) Next(ctx context.Context, setup project.Setup, msgs []Message) (Turn, error) {
	system, tools := msgs[0].Content, len(setup.Tools) > 0
	if tools {
		system += fmt.Sprintf(textProtocol, toJSON(openAITools(setup.Tools)))
	}
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		return Turn{}, ctx.Err()
	}

	// In a file, because a long prompt doesn't fit in an argument on Linux.
	dir, err := os.MkdirTemp("", "tracebench-")
	if err != nil {
		return Turn{}, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "system.txt")
	if err := os.WriteFile(file, []byte(system), 0o600); err != nil {
		return Turn{}, err
	}

	limited, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	cmd := m.command(limited, "-p", "--model", m.model, "--effort", "medium", "--system-prompt-file", file, "--tools", "",
		"--strict-mcp-config", "--setting-sources", "", "--no-session-persistence", "--output-format", "json")
	cmd.Stdin = strings.NewReader(conversationText(msgs[1:], tools))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	data, err := cmd.Output()
	switch {
	case ctx.Err() != nil:
		return Turn{}, ctx.Err()
	case limited.Err() != nil:
		return Turn{}, CaseError{"Claude Code didn't answer in time"}
	}

	var answer struct {
		Result     string
		IsError    bool    `json:"is_error"`
		StopReason string  `json:"stop_reason"`
		Cost       float64 `json:"total_cost_usd"`
		Usage      struct {
			In         int `json:"input_tokens"`
			CacheWrite int `json:"cache_creation_input_tokens"`
			CacheRead  int `json:"cache_read_input_tokens"`
			Out        int `json:"output_tokens"`
		}
	}
	// It explains its own failures in the JSON, even when it exits with an error.
	if json.Unmarshal(data, &answer) != nil {
		return Turn{}, unavailable{ModelError{fmt.Sprintf("Claude Code didn't answer: %s", cmp.Or(excerpt(stderr.Bytes()), fmt.Sprint(err)))}}
	}
	if answer.IsError {
		return Turn{}, unavailable{ModelError{"Claude Code: " + cmp.Or(excerpt([]byte(answer.Result)), "unknown error")}}
	}

	u := answer.Usage
	t := Turn{Model: m.model, LatencyMs: float64(time.Since(start).Microseconds()) / 1000,
		TokensIn: u.In + u.CacheWrite + u.CacheRead, TokensOut: u.Out, CostUSD: answer.Cost}
	switch answer.StopReason {
	case "refusal":
		t.Stopped, t.Thought = declined, "The model declined to answer."
		return t, nil
	case "max_tokens", "model_context_window_exceeded":
		t.Thought = answer.Result
		return t, CaseError{fmt.Sprintf("the model stopped early (%s)", answer.StopReason)}
	}
	t.Reply = strings.TrimSpace(answer.Result)
	if tools {
		return t, t.readProtocol()
	}
	return t, nil
}
