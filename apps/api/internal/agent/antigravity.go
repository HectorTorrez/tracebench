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
	"regexp"
	"slices"
	"strings"
	"time"

	"tracebench/internal/project"
)

const (
	antigravityPrefix   = "antigravity/"
	retiredGeminiPrefix = "gemini/"
	antigravityAgent    = "tracebench"
)

const antigravityAgentFile = `---
name: ` + antigravityAgent + `
description: Follows the instructions of a TraceBench run.
tools: []
excludeDefaultComponents: true
mainAgent: true
subagent: false
---

%s
`

var antigravityModelLine = regexp.MustCompile(`(?m)^([a-z0-9][a-z0-9._-]*)(?:\t| {2,})\S`)

type Antigravity struct {
	bin, model string
	slots      chan struct{}
}

func NewAntigravity(ctx context.Context, model string) (*Antigravity, error) {
	bin, err := exec.LookPath("agy")
	if err != nil {
		return nil, errors.New("Antigravity CLI is not on this machine: install it, and check that the agy command works")
	}
	m := &Antigravity{bin: bin, model: model, slots: make(chan struct{}, sessionAtOnce)}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if m.command(ctx, "login", "--status").Run() != nil {
		return nil, errors.New("Antigravity CLI has no session: run agy login")
	}
	return m, nil
}

func (m *Antigravity) Name() string    { return antigravityPrefix + m.model }
func (m *Antigravity) Simulated() bool { return false }

func (m *Antigravity) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.bin, args...)
	cmd.Dir = os.TempDir()
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "GEMINI_API_KEY=") || strings.HasPrefix(v, "GOOGLE_API_KEY=")
	})
	return cmd
}

func (m *Antigravity) models(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := m.command(ctx, "models").Output()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, match := range antigravityModelLine.FindAllSubmatch(out, -1) {
		names = append(names, string(match[1]))
	}
	return names, nil
}

func (m *Antigravity) Next(ctx context.Context, setup project.Setup, msgs []Message) (Turn, error) {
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

	dir, err := os.MkdirTemp("", "tracebench-")
	if err != nil {
		return Turn{}, err
	}
	defer os.RemoveAll(dir)
	agents := filepath.Join(dir, ".agents", "agents")
	if err := os.MkdirAll(agents, 0o700); err != nil {
		return Turn{}, err
	}
	if err := os.WriteFile(filepath.Join(agents, antigravityAgent+".md"), fmt.Appendf(nil, antigravityAgentFile, system), 0o600); err != nil {
		return Turn{}, err
	}

	limited, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	cmd := m.command(limited, "--model", m.model, "--agent", antigravityAgent, "--no-server", "--disable-slash-commands",
		"--input-format", "stream-json", "--output-format", "stream-json")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(toJSON(map[string]any{
		"event":   "user",
		"message": map[string]string{"content": conversationText(msgs[1:], tools)},
	}) + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	data, err := cmd.Output()
	switch {
	case ctx.Err() != nil:
		return Turn{}, ctx.Err()
	case limited.Err() != nil:
		return Turn{}, CaseError{"Antigravity CLI didn't answer in time"}
	}

	var result struct {
		Status   string
		Response string
		Error    string
		Usage    struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
		}
	}
	for line := range bytes.Lines(data) {
		var e struct {
			Event  string
			Result json.RawMessage
		}
		if json.Unmarshal(line, &e) == nil && e.Event == "result" {
			_ = json.Unmarshal(e.Result, &result)
		}
	}
	if result.Status != "SUCCESS" {
		why := cmp.Or(excerpt([]byte(result.Error)), excerpt(stderr.Bytes()), result.Status, fmt.Sprint(err))
		return Turn{}, unavailable{ModelError{"Antigravity CLI didn't answer: " + why}}
	}

	t := Turn{Model: m.model, LatencyMs: float64(time.Since(start).Microseconds()) / 1000,
		TokensIn: result.Usage.Input, TokensOut: result.Usage.Output, CostUnknown: true}
	t.Reply = strings.TrimSpace(result.Response)
	if tools {
		return t, t.readProtocol()
	}
	return t, nil
}
