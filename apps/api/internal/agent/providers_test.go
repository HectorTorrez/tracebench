package agent

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"tracebench/internal/project"
)

func fakeAntigravity(t *testing.T, answers ...string) (dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake is a shell script")
	}
	dir = t.TempDir()
	script := `#!/bin/sh
work=$PWD
cd "` + dir + `"
[ -n "$GEMINI_API_KEY$GOOGLE_API_KEY" ] && echo leaked > key
if [ "$1" = login ]; then [ ! -e signedout ]; exit; fi
if [ "$1" = models ]; then
  echo "Fetching available models..."
  printf 'gemini-helium-high           Gemini Helium (High)\ngemini-4-neon-low  Gemini Neon (Low)\n'
  exit
fi
n=$(ls | grep -c '^in')
cat > "in$n"
echo "$@" > "args$n"
cp "$work/.agents/agents/tracebench.md" "agent$n"
cat "out$n"
`
	if err := os.WriteFile(filepath.Join(dir, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, a := range answers {
		if err := os.WriteFile(filepath.Join(dir, "out"+string(rune('0'+i))), []byte(a), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GEMINI_API_KEY", "secret")
	t.Setenv("GOOGLE_API_KEY", "secret")
	return dir
}

func antigravitySays(text string) string {
	return `{"event":"init","conversation_id":"c","init":{"cwd":"/tmp","tools":[]}}
{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"partial"}}
{"event":"result","result":{"status":"SUCCESS","response":` + toJSON(text+"\n") + `,"usage":{"input_tokens":12,"output_tokens":3,"thinking_tokens":1,"cache_read_tokens":2,"total_tokens":15}}}
`
}

func TestAntigravityRun(t *testing.T) {
	dir := fakeAntigravity(t,
		antigravitySays(`{"tool":"lookup_order","args":{"order_id":"1042"}}`),
		antigravitySays(`{"tool":"issue_refund","args":{"order_id":"1042","amount":64}}`),
		antigravitySays(`{"reply":"Refunded."}`))
	m, err := NewModel(t.Context(), "antigravity/gemini-helium-high")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := Run(t.Context(), m, "Be kind.", setup(t, project.Refunds, "simple"))
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Passed() || tr.Model != "antigravity/gemini-helium-high" || tr.TokensIn != 36 || tr.TokensOut != 9 || !tr.CostUnknown {
		t.Errorf("got %+v", tr)
	}
	agent, _ := os.ReadFile(filepath.Join(dir, "agent0"))
	for _, want := range []string{"tools: []\n", "excludeDefaultComponents: true\n", "---\n\nBe kind.", "issue_refund"} {
		if !strings.Contains(string(agent), want) {
			t.Errorf("missing %q in the agent %q", want, agent)
		}
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args0"))
	for _, want := range []string{"--model gemini-helium-high", "--agent tracebench", "--no-server", "--disable-slash-commands"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("missing %q in %q", want, args)
		}
	}
	var sent struct {
		Event   string
		Message struct{ Content string }
	}
	in, _ := os.ReadFile(filepath.Join(dir, "in2"))
	if err := json.Unmarshal(in, &sent); err != nil || sent.Event != "user" || !strings.Contains(sent.Message.Content, "[result of issue_refund]") {
		t.Errorf("sent %q, %v", in, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "key")); err == nil {
		t.Error("Antigravity CLI must use the session, not the API key")
	}
}

func TestAntigravityFailures(t *testing.T) {
	msgs := []Message{{Role: "system", Content: "S"}, {Role: "user", Content: "hi"}}
	dir := fakeAntigravity(t, `{"event":"result","result":{"status":"ERROR","response":"","error":"Quota exceeded"}}`, "not json")
	m, err := NewAntigravity(t.Context(), "gemini-helium-high")
	if err != nil {
		t.Fatal(err)
	}
	var gone unavailable
	if _, err := m.Next(t.Context(), project.Setup{}, msgs); !errors.As(err, &gone) || !strings.Contains(err.Error(), "Quota exceeded") {
		t.Errorf("got %v", err)
	}
	if _, err := m.Next(t.Context(), project.Setup{}, msgs); !errors.As(err, &gone) {
		t.Errorf("got %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "signedout"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewModel(t.Context(), "antigravity/gemini-helium-high"); err == nil || !strings.Contains(err.Error(), "agy login") {
		t.Errorf("got %v", err)
	}
}

func TestRetiredGeminiPointsToAntigravity(t *testing.T) {
	const old = "gemini/gemini-2.5-pro"
	if _, err := NewModel(t.Context(), old); err == nil || !strings.Contains(err.Error(), "antigravity/") {
		t.Errorf("got %v", err)
	}
	if !UsesSession(old) {
		t.Error("a computer with an older tracebench must still connect")
	}
}

func fakeOllama(t *testing.T, models []string, replies ...map[string]any) *httptest.Server {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/tags":
			list := make([]map[string]string, 0, len(models))
			for _, name := range models {
				list = append(list, map[string]string{"name": name})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"models": list})
		case "/v1/chat/completions":
			i := int(n.Add(1) - 1)
			if i >= len(replies) {
				http.Error(w, "no more replies", http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(replies[i])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OLLAMA_HOST", srv.URL)
	return srv
}

func TestOllamaRun(t *testing.T) {
	fakeOllama(t, []string{"llama3.2"},
		map[string]any{
			"model": "llama3.2",
			"choices": []map[string]any{{
				"finish_reason": "tool_calls",
				"message": map[string]any{
					"role": "assistant",
					"tool_calls": []map[string]any{{
						"id":       "c1",
						"type":     "function",
						"function": map[string]any{"name": "lookup_order", "arguments": `{"order_id":"1042"}`},
					}},
				},
			}},
			"usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 5},
		},
		map[string]any{
			"model": "llama3.2",
			"choices": []map[string]any{{
				"finish_reason": "tool_calls",
				"message": map[string]any{
					"role": "assistant",
					"tool_calls": []map[string]any{{
						"id":       "c2",
						"type":     "function",
						"function": map[string]any{"name": "issue_refund", "arguments": `{"order_id":"1042","amount":64}`},
					}},
				},
			}},
			"usage": map[string]int{"prompt_tokens": 12, "completion_tokens": 6},
		},
		map[string]any{
			"model": "llama3.2",
			"choices": []map[string]any{{
				"finish_reason": "stop",
				"message":       map[string]any{"role": "assistant", "content": "Refunded."},
			}},
			"usage": map[string]int{"prompt_tokens": 14, "completion_tokens": 4},
		},
	)
	m, err := NewModel(t.Context(), "ollama/llama3.2")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := Run(t.Context(), m, "Be kind.", setup(t, project.Refunds, "simple"))
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Passed() || tr.Model != "ollama/llama3.2" || tr.TokensIn != 36 || tr.TokensOut != 15 {
		t.Errorf("got %+v", tr)
	}
}

func TestOllamaFailures(t *testing.T) {
	fakeOllama(t, nil)
	if _, err := NewModel(t.Context(), "ollama/llama3.2"); err == nil || !strings.Contains(err.Error(), "ollama pull") {
		t.Errorf("got %v", err)
	}
	t.Setenv("OLLAMA_HOST", "http://127.0.0.1:1")
	if _, err := NewModel(t.Context(), "ollama/llama3.2"); err == nil || !strings.Contains(err.Error(), "ollama serve") {
		t.Errorf("got %v", err)
	}
}

func fakeOpenCode(t *testing.T, answers ...string) (dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake is a shell script")
	}
	dir = t.TempDir()
	script := `#!/bin/sh
cd "` + dir + `"
if [ "$1" = models ]; then printf 'anthropic/claude-sonnet-4-5\nopencode/big-pickle\n'; exit; fi
n=$(ls | grep -c '^args')
echo "$@" > "args$n"
cat "out$n"
`
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, a := range answers {
		if err := os.WriteFile(filepath.Join(dir, "out"+string(rune('0'+i))), []byte(a), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func openCodeSays(text string) string {
	return `{"type":"text","part":{"type":"text","text":` + toJSON(text) + `}}
{"type":"step_finish","part":{"type":"step-finish","cost":0.01,"tokens":{"input":10,"output":4,"cache":{"read":2,"write":1}}}}
`
}

func TestOpenCodeRun(t *testing.T) {
	dir := fakeOpenCode(t,
		openCodeSays(`{"tool":"lookup_order","args":{"order_id":"1042"}}`),
		openCodeSays(`{"tool":"issue_refund","args":{"order_id":"1042","amount":64}}`),
		openCodeSays(`{"reply":"Refunded."}`))
	m, err := NewModel(t.Context(), "opencode/anthropic/claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := Run(t.Context(), m, "Be kind.", setup(t, project.Refunds, "simple"))
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Passed() || tr.Model != "opencode/anthropic/claude-sonnet-4-5" || tr.TokensIn != 39 || tr.TokensOut != 12 || tr.CostUnknown {
		t.Errorf("got %+v", tr)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args0"))
	for _, want := range []string{"run", "--format json", "--archived", "--model anthropic/claude-sonnet-4-5", "Be kind."} {
		if !strings.Contains(string(args), want) {
			t.Errorf("missing %q in %q", want, string(args))
		}
	}
}

func TestOpenCodeFailures(t *testing.T) {
	msgs := []Message{{Role: "system", Content: "S"}, {Role: "user", Content: "hi"}}
	fakeOpenCode(t, `{"type":"error","error":{"data":{"message":"Provider not configured"}}}`, "")
	m, err := NewOpenCode(t.Context(), "anthropic/claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	var gone unavailable
	if _, err := m.Next(t.Context(), project.Setup{}, msgs); !errors.As(err, &gone) || !strings.Contains(err.Error(), "Provider not configured") {
		t.Errorf("got %v", err)
	}
	if _, err := m.Next(t.Context(), project.Setup{}, msgs); !errors.As(err, &gone) {
		t.Errorf("got %v", err)
	}
}
