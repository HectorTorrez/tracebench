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
	"strings"
	"time"

	"tracebench/internal/project"
)

const openCodePrefix = "opencode/"

type OpenCode struct {
	bin, model string
	slots      chan struct{}
}

func NewOpenCode(ctx context.Context, model string) (*OpenCode, error) {
	bin, err := exec.LookPath("opencode")
	if err != nil {
		return nil, errors.New("OpenCode is not on this machine: install it, and check that the opencode command works")
	}
	return &OpenCode{bin: bin, model: model, slots: make(chan struct{}, sessionAtOnce)}, nil
}

func (m *OpenCode) Name() string    { return openCodePrefix + m.model }
func (m *OpenCode) Simulated() bool { return false }

func (m *OpenCode) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.bin, args...)
	cmd.Dir = os.TempDir()
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

func (m *OpenCode) models(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := m.command(ctx, "models").Output()
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range bytes.Lines(out) {
		name := strings.TrimSpace(string(line))
		if name == "" || !strings.Contains(name, "/") || strings.ContainsAny(name, " \t") {
			continue
		}
		if len(openCodePrefix+name) <= 100 {
			names = append(names, name)
		}
	}
	return names, nil
}

func (m *OpenCode) Next(ctx context.Context, setup project.Setup, msgs []Message) (Turn, error) {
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

	prompt := conversationText(msgs[1:], tools)
	if strings.TrimSpace(system) != "" {
		prompt = "[system]\n" + system + "\n\n" + prompt
	}

	limited, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	cmd := m.command(limited, "run", "--format", "json", "--archived", "--model", m.model, prompt)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	data, err := cmd.Output()
	switch {
	case ctx.Err() != nil:
		return Turn{}, ctx.Err()
	case limited.Err() != nil:
		return Turn{}, CaseError{"OpenCode didn't answer in time"}
	}

	t := Turn{Model: m.model, LatencyMs: float64(time.Since(start).Microseconds()) / 1000}
	var reply strings.Builder
	var done bool
	var failure string
	for line := range bytes.Lines(data) {
		var e struct {
			Type    string
			Message string
			Error   struct {
				Message string
				Data    struct{ Message string }
			}
			Part struct {
				Text    string
				Message string
				Cost    float64
				Tokens  struct {
					Input  int
					Output int
					Cache  struct {
						Read  int
						Write int
					}
				}
			}
		}
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch e.Type {
		case "text":
			reply.WriteString(e.Part.Text)
		case "step_finish":
			done = true
			t.TokensIn += e.Part.Tokens.Input + e.Part.Tokens.Cache.Read + e.Part.Tokens.Cache.Write
			t.TokensOut += e.Part.Tokens.Output
			t.CostUSD += e.Part.Cost
		case "error":
			failure = cmp.Or(e.Error.Data.Message, e.Error.Message, e.Part.Message, e.Message)
		}
	}
	t.Reply = strings.TrimSpace(reply.String())
	if !done && t.Reply == "" {
		why := cmp.Or(excerpt([]byte(failure)), excerpt(stderr.Bytes()), fmt.Sprint(err))
		return Turn{}, unavailable{ModelError{"OpenCode didn't answer: " + why}}
	}
	if t.CostUSD == 0 {
		t.CostUnknown = true
	}
	if tools {
		return t, t.readProtocol()
	}
	return t, nil
}
