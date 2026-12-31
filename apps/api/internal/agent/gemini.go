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

const geminiPrefix = "gemini/"

func GeminiModels() []string {
	return []string{"gemini-2.5-pro", "gemini-2.5-flash", "gemini-2.5-flash-lite"}
}

type Gemini struct {
	bin, model string
	slots      chan struct{}
}

func geminiHome() string {
	if h := strings.TrimSpace(os.Getenv("GEMINI_CLI_HOME")); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

func geminiSignedIn() bool {
	home := geminiHome()
	if home == "" {
		return false
	}
	for _, name := range []string{"oauth_creds.json", "google_accounts.json", "settings.json"} {
		if _, err := os.Stat(filepath.Join(home, ".gemini", name)); err == nil {
			return true
		}
	}
	return false
}

func NewGemini(ctx context.Context, model string) (*Gemini, error) {
	bin, err := exec.LookPath("gemini")
	if err != nil {
		return nil, errors.New("Gemini CLI is not on this machine: install it, and check that the gemini command works")
	}
	if !geminiSignedIn() {
		return nil, errors.New("Gemini CLI has no session: run gemini to sign in")
	}
	return &Gemini{bin: bin, model: model, slots: make(chan struct{}, sessionAtOnce)}, nil
}

func (m *Gemini) Name() string    { return geminiPrefix + m.model }
func (m *Gemini) Simulated() bool { return false }

func (m *Gemini) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.bin, args...)
	cmd.Dir = os.TempDir()
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "GEMINI_API_KEY=") || strings.HasPrefix(v, "GOOGLE_API_KEY=")
	})
	return cmd
}

func (m *Gemini) Next(ctx context.Context, setup project.Setup, msgs []Message) (Turn, error) {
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
	file := filepath.Join(dir, "system.md")
	if err := os.WriteFile(file, []byte(cmp.Or(system, " ")), 0o600); err != nil {
		return Turn{}, err
	}

	limited, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	cmd := m.command(limited, "-m", m.model, "--output-format", "json", "-p", "")
	cmd.Dir = dir
	cmd.Env = append(cmd.Env, "GEMINI_SYSTEM_MD="+file)
	cmd.Stdin = strings.NewReader(conversationText(msgs[1:], tools))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	data, err := cmd.Output()
	switch {
	case ctx.Err() != nil:
		return Turn{}, ctx.Err()
	case limited.Err() != nil:
		return Turn{}, CaseError{"Gemini CLI didn't answer in time"}
	}

	var answer struct {
		Response string `json:"response"`
		Error    *struct {
			Message string `json:"message"`
		} `json:"error"`
		Stats struct {
			PromptTokens   int `json:"promptTokens"`
			ResponseTokens int `json:"responseTokens"`
			Models         map[string]struct {
				Tokens struct {
					Input      int `json:"input"`
					Prompt     int `json:"prompt"`
					Candidates int `json:"candidates"`
					Cached     int `json:"cached"`
				} `json:"tokens"`
			} `json:"models"`
		} `json:"stats"`
	}
	if json.Unmarshal(data, &answer) != nil {
		return Turn{}, unavailable{ModelError{fmt.Sprintf("Gemini CLI didn't answer: %s", cmp.Or(excerpt(stderr.Bytes()), fmt.Sprint(err)))}}
	}
	if answer.Error != nil && answer.Error.Message != "" {
		return Turn{}, unavailable{ModelError{"Gemini CLI: " + cmp.Or(excerpt([]byte(answer.Error.Message)), "unknown error")}}
	}

	tokensIn, tokensOut := answer.Stats.PromptTokens, answer.Stats.ResponseTokens
	for _, ms := range answer.Stats.Models {
		tokensIn += cmp.Or(ms.Tokens.Prompt, ms.Tokens.Input) + ms.Tokens.Cached
		tokensOut += ms.Tokens.Candidates
	}
	t := Turn{Model: m.model, LatencyMs: float64(time.Since(start).Microseconds()) / 1000,
		TokensIn: tokensIn, TokensOut: tokensOut, CostUnknown: true}
	t.Reply = strings.TrimSpace(answer.Response)
	if tools {
		return t, t.readProtocol()
	}
	return t, nil
}
