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

const codexPrefix = "codex/"

// Codex asks the Codex installed on this machine, with the ChatGPT account its user already
// has there. Like ClaudeCode, it only gets text in and out.
type Codex struct {
	bin, model string
	slots      chan struct{}
}

// codexOff leaves Codex without anything to act with. A prompt under test can say anything,
// so it must not be able to read this machine: there is no shell, and code mode, the way
// some models reach the other tools, has nothing to run in.
var codexOff = func() (args []string) {
	for _, f := range []string{"shell_tool", "unified_exec", "code_mode_host", "apps", "plugins", "hooks", "multi_agent", "multi_agent_v2",
		"browser_use", "computer_use", "in_app_browser", "image_generation", "view_image", "goals", "tool_suggest", "sleep_tool"} {
		args = append(args, "-c", "features."+f+"=false")
	}
	for _, c := range []string{`web_search="disabled"`, "agents.enabled=false", "project_doc_max_bytes=0", "skills.include_instructions=false",
		"include_permissions_instructions=false", "include_environment_context=false"} {
		args = append(args, "-c", c)
	}
	return args
}()

// NewCodex checks that Codex is installed and has a session, which is free. A wrong model
// is reported when it is used.
func NewCodex(ctx context.Context, model string) (*Codex, error) {
	bin, err := exec.LookPath("codex")
	if err != nil {
		return nil, errors.New("Codex is not on this machine: install it, and check that the codex command works")
	}
	m := &Codex{bin: bin, model: model, slots: make(chan struct{}, sessionAtOnce)}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := m.command(ctx, "login", "status").Run(); err != nil {
		return nil, errors.New("Codex has no session: run codex login")
	}
	return m, nil
}

func (m *Codex) Name() string    { return codexPrefix + m.model }
func (m *Codex) Simulated() bool { return false }

func (m *Codex) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.bin, args...)
	cmd.Dir = os.TempDir()
	cmd.WaitDelay = 5 * time.Second
	// With a key in the environment, Codex would charge it instead of using the session.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "OPENAI_API_KEY=") || strings.HasPrefix(v, "CODEX_API_KEY=")
	})
	return cmd
}

// models are the ones Codex offers to its user.
func (m *Codex) models(ctx context.Context) ([]string, error) {
	out, err := m.command(ctx, "debug", "models").Output()
	if err != nil {
		return nil, err
	}
	var catalog struct {
		Models []struct{ Slug, Visibility string }
	}
	if err := json.Unmarshal(out, &catalog); err != nil {
		return nil, err
	}
	var names []string
	for _, c := range catalog.Models {
		if c.Visibility == "list" && c.Slug != "" {
			names = append(names, c.Slug)
		}
	}
	return names, nil
}

func (m *Codex) Next(ctx context.Context, setup project.Setup, msgs []Message) (Turn, error) {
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
	file := filepath.Join(dir, "system.txt")
	if err := os.WriteFile(file, []byte(cmp.Or(system, " ")), 0o600); err != nil {
		return Turn{}, err
	}

	limited, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	args := append([]string{"exec", "--json", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check",
		"--sandbox", "read-only", "--model", m.model}, codexOff...)
	// A JSON string is also a TOML string.
	cmd := m.command(limited, append(args, "-c", "model_instructions_file="+toJSON(file), "-c", `model_reasoning_effort="medium"`, "-")...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(conversationText(msgs[1:], tools))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	data, err := cmd.Output()
	switch {
	case ctx.Err() != nil:
		return Turn{}, ctx.Err()
	case limited.Err() != nil:
		return Turn{}, CaseError{"Codex didn't answer in time"}
	}

	t := Turn{Model: m.model, LatencyMs: float64(time.Since(start).Microseconds()) / 1000, CostUnknown: true}
	var done bool
	var failure string
	for line := range bytes.Lines(data) {
		var e struct {
			Type    string
			Message string
			Item    struct{ Type, Text string }
			Error   struct{ Message string }
			Usage   struct {
				In  int `json:"input_tokens"` // with the cached ones
				Out int `json:"output_tokens"`
			}
		}
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch e.Type {
		case "item.completed":
			if e.Item.Type == "agent_message" { // the last one is the answer
				t.Reply = strings.TrimSpace(e.Item.Text)
			}
		case "turn.completed":
			done, t.TokensIn, t.TokensOut = true, e.Usage.In, e.Usage.Out
		case "error":
			failure = e.Message
		case "turn.failed":
			failure = cmp.Or(e.Error.Message, failure)
		}
	}
	if !done {
		why := cmp.Or(excerpt([]byte(failure)), excerpt(stderr.Bytes()), fmt.Sprint(err))
		return Turn{}, unavailable{ModelError{"Codex didn't answer: " + why}}
	}
	if tools {
		return t, t.readProtocol()
	}
	return t, nil
}
