package agent

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tracebench/internal/project"
)

type openAIRequest struct {
	Model    string
	Messages []map[string]any
	Tools    []struct {
		Function struct {
			Name       string
			Parameters struct{ Required []string }
		}
	}
	Parallel *bool `json:"parallel_tool_calls"`
}

// fakeOpenAI answers like Chat Completions and keeps the requests it received.
func fakeOpenAI(t *testing.T, answer func(w http.ResponseWriter, turn int)) (*OpenAI, *[]openAIRequest) {
	t.Helper()
	var got []openAIRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key" {
			t.Errorf("got credentials %q", r.Header.Get("Authorization"))
		}
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("got %s", r.URL.Path)
		}
		var req openAIRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		got = append(got, req)
		answer(w, len(got))
	}))
	t.Cleanup(srv.Close)
	m, err := NewOpenAI(t.Context(), "vendor/tiny", srv.URL+"/v1/", "key")
	if err != nil {
		t.Fatal(err)
	}
	m.wait = time.Millisecond
	return m, &got
}

func choice(finish, message string) string {
	return `{"model":"tiny-1","choices":[{"finish_reason":"` + finish + `","message":` + message + `}],"usage":{"prompt_tokens":100,"completion_tokens":10,"cost":7}}`
}

const (
	askLookup = `{"role":"assistant","content":"Let me look.","reasoning_content":"Find the order.","tool_calls":[{"id":"c1","type":"function","function":{"name":"lookup_order","arguments":"{\"order_id\":\"1042\"}"}}]}`
	askRefund = `{"role":"assistant","content":null,"tool_calls":[{"id":"c2","type":"function","function":{"name":"issue_refund","arguments":{"order_id":"1042","amount":64}}}]}`
	sayDone   = `{"role":"assistant","content":" Refunded. "}`
)

func openAIHappy(w http.ResponseWriter, turn int) {
	switch turn {
	case 1:
		_, _ = w.Write([]byte(choice("tool_calls", askLookup)))
	case 2: // some servers finish calls with "stop"
		_, _ = w.Write([]byte(choice("stop", askRefund)))
	default:
		_, _ = w.Write([]byte(choice("stop", sayDone)))
	}
}

func TestOpenAIRunAndFork(t *testing.T) {
	m, got := fakeOpenAI(t, openAIHappy)
	tr, err := Run(t.Context(), m, "Be kind.", setup(t, project.Refunds, "simple"))
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Passed() || tr.TokensIn != 300 || tr.TokensOut != 30 || tr.CostUSD != 0 || !tr.CostUnknown || tr.Spans[0].Output != "Refunded." {
		t.Errorf("got %+v", tr)
	}
	if !strings.HasPrefix(tr.Model, "127.0.0.1:") || !strings.HasSuffix(tr.Model, "/vendor/tiny") || modelSpans(tr)[0].Name != "tiny-1" {
		t.Errorf("got %s, %s", tr.Model, modelSpans(tr)[0].Name)
	}
	last := (*got)[2]
	if last.Model != "vendor/tiny" || last.Parallel == nil || *last.Parallel || len(last.Tools) != 5 || len(last.Tools[3].Function.Parameters.Required) != 2 || len(last.Messages) != 6 {
		t.Fatalf("got %+v", last)
	}
	if last.Messages[0]["content"] != "Be kind." || last.Messages[2]["reasoning_content"] != "Find the order." || last.Messages[3]["tool_call_id"] != "c1" || last.Messages[5]["tool_call_id"] != "c2" {
		t.Errorf("the model's messages should go back as they came: %+v", last.Messages)
	}

	*got = nil
	f, err := Fork(t.Context(), m, tr, modelSpans(tr)[1].ID, "New.")
	if err != nil {
		t.Fatal(err)
	}
	sent := (*got)[0].Messages
	b, _ := json.Marshal(sent[2])
	if sent[0]["content"] != "New." || sent[2]["content"] != "Let me look." || !strings.Contains(string(b), `"arguments":"{\"order_id\":\"1042\"}"`) ||
		!strings.Contains(string(b), sent[3]["tool_call_id"].(string)) || !f.CostUnknown {
		t.Errorf("got %+v", sent)
	}
}

func TestOpenAIFailsOneCase(t *testing.T) {
	two := `{"role":"assistant","tool_calls":[{"id":"a","function":{"name":"look"}},{"id":"b","function":{"name":"refund"}}]}`
	for want, body := range map[string]string{
		severalCalls:                                choice("tool_calls", two),
		"the model stopped early (length)":          choice("length", `{"content":"I was"}`),
		"the model stopped early (error)":           choice("error", `{"content":""}`),
		declined:                                    choice("stop", `{"content":null,"refusal":"No."}`),
		"the model sent invalid arguments for look": choice("tool_calls", `{"tool_calls":[{"id":"a","function":{"name":"look","arguments":"{\"id\":"}}]}`),
	} {
		m, _ := fakeOpenAI(t, func(w http.ResponseWriter, _ int) { _, _ = w.Write([]byte(body)) })
		tr, err := Run(t.Context(), m, "p", store(project.Check{Kind: project.NotCalled, Tool: "refund"}))
		if err != nil {
			t.Errorf("%s: %v", want, err)
			continue
		}
		if tr.Passed() || tr.Checks[0].Got != want || tr.TokensIn != 100 {
			t.Errorf("%s: got %+v", want, tr.Checks)
		}
	}
	m, _ := fakeOpenAI(t, func(w http.ResponseWriter, _ int) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"code":"context_length_exceeded","message":"too long"}}`))
	})
	if tr, err := Run(t.Context(), m, "p", store()); err != nil || tr.Status != "error" {
		t.Errorf("got %v", err)
	}
}

func TestOpenAIErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		status     int
		body, want string
		tries      int
	}{
		"key":     {401, `{"error":{"message":"bad key"}}`, "OPENAI_API_KEY (bad key)", 1},
		"model":   {404, `{"error":{"message":"no such model"}}`, "doesn't have the model vendor/tiny", 1},
		"tools":   {400, `{"error":{"message":"tiny does not support tools"}}`, "rejected the request: tiny does not support tools", 1},
		"quota":   {429, `{"error":{"code":"insufficient_quota","message":"add credit"}}`, "add credit", 1},
		"limit":   {429, `{"error":"slow down"}`, "rate limit", 5},
		"down":    {503, `oops`, "oops", 5},
		"gateway": {200, `{"error":{"code":402,"message":"no credit"}}`, "no credit", 1},
		"page":    {200, `<html>`, "check OPENAI_BASE_URL", 1},
	} {
		m, got := fakeOpenAI(t, func(w http.ResponseWriter, _ int) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		})
		_, err := Run(t.Context(), m, "p", store())
		var me ModelError
		if !errors.As(err, &me) || !strings.Contains(me.Msg, tc.want) || len(*got) != tc.tries {
			t.Errorf("%s: got %v after %d tries", name, err, len(*got))
		}
	}
}

func TestOpenAIRetries(t *testing.T) {
	var at []time.Time
	m, _ := fakeOpenAI(t, func(w http.ResponseWriter, turn int) {
		at = append(at, time.Now())
		if turn == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		_, _ = w.Write([]byte(choice("stop", sayDone)))
	})
	if tr, err := Run(t.Context(), m, "p", store(project.Check{Kind: project.Replies})); err != nil || !tr.Passed() {
		t.Fatal(err)
	}
	if len(at) != 2 || at[1].Sub(at[0]) < time.Second {
		t.Errorf("it should wait what the server says: %v", at)
	}

	// Some models reject the parameter that asks for one call at a time.
	m, got := fakeOpenAI(t, func(w http.ResponseWriter, turn int) {
		if turn == 1 {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: 'parallel_tool_calls'"}}`))
			return
		}
		_, _ = w.Write([]byte(choice("stop", sayDone)))
	})
	for range 2 {
		if _, err := Run(t.Context(), m, "p", store()); err != nil {
			t.Fatal(err)
		}
	}
	if len(*got) != 3 || (*got)[2].Parallel != nil {
		t.Errorf("it should remember: %d requests", len(*got))
	}
}

func TestOpenRouterTellsTheCost(t *testing.T) {
	m, _ := fakeOpenAI(t, openAIHappy)
	m.host = "openrouter.ai"
	tr, err := Run(t.Context(), m, "p", setup(t, project.Refunds, "simple"))
	if err != nil {
		t.Fatal(err)
	}
	if tr.CostUSD != 21 || tr.CostUnknown {
		t.Errorf("got %v", tr.CostUSD)
	}
}

func TestNewModel(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_BASE_URL", "")
	if m, err := NewModel(t.Context(), ""); err != nil || !m.Simulated() {
		t.Errorf("got %v", err)
	}
	for name, want := range map[string]string{
		"gpt-x":        "claude-opus-5-6",
		"openai/":      "openai/<model id>",
		"openai/gpt-x": "OPENAI_API_KEY",
	} {
		if _, err := NewModel(t.Context(), name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("there is no key to send")
		}
		w.WriteHeader(404) // it doesn't list its models
	}))
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	if _, err := NewModel(t.Context(), "openai/qwen3:8b"); err != nil {
		t.Error(err)
	}
	srv.Close()
	if _, err := NewModel(t.Context(), "openai/qwen3:8b"); err == nil || !strings.Contains(err.Error(), "couldn't reach") {
		t.Errorf("got %v", err)
	}
	t.Setenv("OPENAI_BASE_URL", "localhost:11434")
	if _, err := NewModel(t.Context(), "openai/qwen3:8b"); err == nil || !strings.Contains(err.Error(), "http://") {
		t.Errorf("got %v", err)
	}
}
