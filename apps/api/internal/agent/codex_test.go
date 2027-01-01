package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"tracebench/internal/project"
)

func fakeCodex(t *testing.T, answers ...string) (dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake is a shell script")
	}
	dir = t.TempDir()
	script := `#!/bin/sh
cd "` + dir + `"
[ -n "$OPENAI_API_KEY$CODEX_API_KEY" ] && echo leaked > key
if [ "$1" = login ]; then [ ! -f signedout ]; exit; fi
if [ "$1" = debug ]; then echo '{"models":[{"slug":"gpt-b","visibility":"list"},{"slug":"gpt-hidden","visibility":"hide"}]}'; exit; fi
n=$(ls | grep -c '^in')
cat > "in$n"
echo "$@" > "args$n"
for a in "$@"; do case "$a" in model_instructions_file=*) f=${a#*=\"}; cat "${f%\"}" > "system$n";; esac; done
cat "out$n"
`
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, a := range answers {
		if err := os.WriteFile(filepath.Join(dir, "out"+string(rune('0'+i))), []byte(a), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("OPENAI_API_KEY", "secret")
	t.Setenv("CODEX_API_KEY", "secret")
	return dir
}

func codexSays(text string) string {
	return `{"type":"item.completed","item":{"type":"error","message":"code mode is off"}}
{"type":"item.completed","item":{"type":"agent_message","text":` + toJSON(text) + `}}
{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":2}}
`
}

func TestCodexRun(t *testing.T) {
	dir := fakeCodex(t,
		codexSays(`{"tool":"lookup_order","args":{"order_id":"1042"}}`),
		codexSays(`{"tool":"issue_refund","args":{"order_id":"1042","amount":64}}`),
		codexSays(`{"reply":"Refunded."}`))
	m, err := NewModel(t.Context(), "codex/gpt-b")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := Run(t.Context(), m, "Be kind.", setup(t, project.Refunds, "simple"))
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Passed() || tr.Model != "codex/gpt-b" || tr.TokensIn != 30 || tr.TokensOut != 6 || !tr.CostUnknown {
		t.Errorf("got %+v", tr)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args0"))
	for _, want := range []string{"features.shell_tool=false", "features.code_mode_host=false", "--sandbox read-only", "--ignore-user-config"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("a prompt could act on this machine: %s is missing", want)
		}
	}
	if s, _ := os.ReadFile(filepath.Join(dir, "system0")); !strings.HasPrefix(string(s), "Be kind.") || !strings.Contains(string(s), "issue_refund") {
		t.Errorf("got the system prompt %q", s)
	}
	if _, err := os.Stat(filepath.Join(dir, "key")); err == nil {
		t.Error("Codex must use the session, not the API key")
	}
}

func TestCodexFailures(t *testing.T) {
	msgs := []Message{{Role: "system", Content: "S"}, {Role: "user", Content: "hi"}}
	dir := fakeCodex(t, `{"type":"turn.failed","error":{"message":"You've hit your usage limit"}}`, "")
	m, err := NewCodex(t.Context(), "gpt-b")
	if err != nil {
		t.Fatal(err)
	}
	var gone unavailable
	if _, err := m.Next(t.Context(), project.Setup{}, msgs); !errors.As(err, &gone) || !strings.Contains(err.Error(), "usage limit") {
		t.Errorf("got %v", err)
	}
	if _, err := m.Next(t.Context(), project.Setup{}, msgs); !errors.As(err, &gone) {
		t.Errorf("got %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "signedout"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewModel(t.Context(), "codex/gpt-b"); err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Errorf("got %v", err)
	}
}

func TestSessions(t *testing.T) {
	fakeClaudeCode(t)
	fakeCodex(t)
	fakeAntigravity(t)
	fakeOllama(t, []string{"llama3.2"})
	fakeOpenCode(t)
	models, problems := Sessions(t.Context())
	names := SessionNames(models)
	for _, want := range []string{"claude-code/claude-opus-5-6", "codex/gpt-b", "antigravity/gemini-helium-high", "antigravity/gemini-4-neon-low", "ollama/llama3.2", "opencode/anthropic/claude-sonnet-4-5"} {
		if !slices.Contains(names, want) {
			t.Errorf("missing %s in %v (problems: %v)", want, names, problems)
		}
	}
	if len(problems) > 0 || slices.Contains(names, "codex/gpt-hidden") {
		t.Errorf("got %v, %v", names, problems)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("OLLAMA_HOST", "http://127.0.0.1:1")
	if models, problems := Sessions(t.Context()); len(models) != 0 || len(problems) != 5 {
		t.Errorf("got %v, %v", models, problems)
	}
}

func TestTurnAnswerKeepsTheError(t *testing.T) {
	for _, want := range []error{nil, CaseError{"one"}, Unavailable("all")} {
		sent := TurnRequest{ID: "1", Model: "m", Messages: make([]Message, 2)}.Take(t.Context(), map[string]Model{"m": failing{want}})
		var got TurnAnswer
		if err := json.Unmarshal([]byte(toJSON(sent)), &got); err != nil {
			t.Fatal(err)
		}
		if turn, err := got.Result(); !errors.Is(err, want) || want == nil && (turn.Reply != "hi" || turn.TokensIn != 3) {
			t.Errorf("sent %v, got %+v, %v", want, turn, err)
		}
	}
}

type failing struct{ err error }

func (failing) Name() string    { return "m" }
func (failing) Simulated() bool { return false }
func (f failing) Next(_ context.Context, _ project.Setup, _ []Message) (Turn, error) {
	return Turn{Decision: Decision{Reply: "hi"}, TokensIn: 3}, f.err
}
