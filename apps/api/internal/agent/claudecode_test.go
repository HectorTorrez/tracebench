package agent

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"tracebench/internal/project"
)

// fakeClaudeCode puts a claude command in the PATH that answers with each of the results in
// turn, and keeps what it was asked.
func fakeClaudeCode(t *testing.T, answers ...string) (dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake is a shell script")
	}
	dir = t.TempDir()
	script := `#!/bin/sh
cd "` + dir + `"
[ -n "$ANTHROPIC_API_KEY" ] && echo leaked > key
if [ "$1" = auth ]; then cat auth; exit; fi
n=$(ls | grep -c '^in')
cat > "in$n"
while [ $# -gt 0 ]; do [ "$1" = --system-prompt-file ] && cat "$2" > "system$n"; shift; done
cat "out$n"
`
	write := func(name, text string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("claude", script, 0o755)
	write("auth", `{"loggedIn": true}`, 0o600)
	for i, a := range answers {
		write("out"+string(rune('0'+i)), a, 0o600)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ANTHROPIC_API_KEY", "secret")
	return dir
}

func claudeSays(text string) string {
	return `{"result":` + toJSON(text) + `,"is_error":false,"stop_reason":"end_turn","total_cost_usd":0.5,"usage":{"input_tokens":1,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":4}}`
}

func TestClaudeCodeRun(t *testing.T) {
	dir := fakeClaudeCode(t,
		claudeSays(`{"tool":"lookup_order","args":{"order_id":"1042"}}`),
		claudeSays("Now the refund.\n```json\n"+`{"tool":"issue_refund","args":{"order_id":"1042","amount":64}}`+"\n```"),
		claudeSays(`{"reply":" Refunded. "}`))
	m, err := NewModel(t.Context(), "claude-code/opus")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := Run(t.Context(), m, "Be kind.", setup(t, project.Refunds, "simple"))
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Passed() || tr.Spans[0].Output != "Refunded." || tr.Model != "claude-code/opus" || tr.TokensIn != 963 || tr.CostUSD != 1.5 || tr.CostUnknown {
		t.Errorf("got %+v", tr)
	}
	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return string(b)
	}
	if s := read("system0"); !strings.HasPrefix(s, "Be kind.") || !strings.Contains(s, "issue_refund") {
		t.Errorf("got the system prompt %q", s)
	}
	if last := read("in2"); !strings.Contains(last, "[result of lookup_order]") || !strings.Contains(last, `"tool":"issue_refund"`) {
		t.Errorf("got the conversation %q", last)
	}
	if read("key") != "" {
		t.Error("Claude Code must use the session, not the API key")
	}
}

func TestClaudeCodeWithoutTools(t *testing.T) {
	// Suggestions and the judge ask for JSON of their own, which must arrive untouched.
	dir := fakeClaudeCode(t, claudeSays(`{"reply":"mine","tests":[]}`))
	m, err := NewClaudeCode(t.Context(), "opus")
	if err != nil {
		t.Fatal(err)
	}
	turn, err := m.Next(t.Context(), project.Setup{}, []Message{{Role: "system", Content: "S"}, {Role: "user", Content: "hi"}})
	if err != nil || turn.Reply != `{"reply":"mine","tests":[]}` {
		t.Errorf("got %+v, %v", turn, err)
	}
	system, _ := os.ReadFile(filepath.Join(dir, "system0"))
	in, _ := os.ReadFile(filepath.Join(dir, "in0"))
	if string(system) != "S" || string(in) != "hi" {
		t.Errorf("got %q and %q", system, in)
	}
}

func TestClaudeCodeFailures(t *testing.T) {
	msgs := []Message{{Role: "system", Content: "S"}, {Role: "user", Content: "hi"}}
	tools := project.Setup{Tools: []project.Tool{{Name: "a"}}}
	fakeClaudeCode(t, `{"is_error":true,"result":"You've hit your limit"}`, `not json`, `{"stop_reason":"max_tokens"}`, `{"stop_reason":"refusal"}`,
		claudeSays(`{"tool":"a","args":{}}{"tool":"a","args":{}}`), claudeSays("Plain {text}."))
	m, err := NewClaudeCode(t.Context(), "opus")
	if err != nil {
		t.Fatal(err)
	}
	var gone unavailable
	var one CaseError
	if _, err := m.Next(t.Context(), tools, msgs); !errors.As(err, &gone) || !strings.Contains(err.Error(), "hit your limit") {
		t.Errorf("got %v", err)
	}
	if _, err := m.Next(t.Context(), tools, msgs); !errors.As(err, &gone) {
		t.Errorf("got %v", err)
	}
	if _, err := m.Next(t.Context(), tools, msgs); !errors.As(err, &one) {
		t.Errorf("got %v", err)
	}
	if turn, err := m.Next(t.Context(), tools, msgs); err != nil || turn.Stopped == "" {
		t.Errorf("got %+v, %v", turn, err)
	}
	if _, err := m.Next(t.Context(), tools, msgs); !errors.As(err, &one) {
		t.Errorf("two calls at once must not pass for one: %v", err)
	}
	if turn, err := m.Next(t.Context(), tools, msgs); err != nil || turn.Reply != "Plain {text}." {
		t.Errorf("got %+v, %v", turn, err)
	}
}

func TestClaudeCodeNeedsASession(t *testing.T) {
	dir := fakeClaudeCode(t)
	if err := os.WriteFile(filepath.Join(dir, "auth"), []byte(`{"loggedIn": false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewModel(t.Context(), "claude-code/opus"); err == nil || !strings.Contains(err.Error(), "auth login") {
		t.Errorf("got %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := NewModel(t.Context(), "claude-code/opus"); err == nil || !strings.Contains(err.Error(), "install it") {
		t.Errorf("got %v", err)
	}
}
