package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"tracebench/internal/project"
)

const (
	openAIPrefix     = "openai/"
	openRouterPrefix = "openrouter/"
	googlePrefix     = "google/"
	openAIURL        = "https://api.openai.com/v1"
	openRouterURL    = "https://openrouter.ai/api/v1"
	googleOpenAIURL  = "https://generativelanguage.googleapis.com/v1beta/openai"
	openAITimeout    = 10 * time.Minute
	openAIRetries    = 4
	maxRetryAfter    = time.Minute
	maxOpenAIAnswer  = 16 << 20
)

type OpenAI struct {
	client           *http.Client
	base, key, model string
	host             string
	wait             time.Duration
	noParallel       atomic.Bool
}

func NewModel(ctx context.Context, name string) (Model, error) {
	if name == "" {
		return SimModel{}, nil
	}
	if id, ok := strings.CutPrefix(name, openAIPrefix); ok && id != "" {
		return NewOpenAI(ctx, id, os.Getenv("OPENAI_BASE_URL"), os.Getenv("OPENAI_API_KEY"))
	}
	if id, ok := strings.CutPrefix(name, openRouterPrefix); ok && id != "" {
		return NewOpenAI(ctx, id, cmp.Or(os.Getenv("OPENROUTER_BASE_URL"), openRouterURL), cmp.Or(os.Getenv("OPENROUTER_API_KEY"), os.Getenv("OPENAI_API_KEY")))
	}
	if id, ok := strings.CutPrefix(name, googlePrefix); ok && id != "" {
		return NewOpenAI(ctx, id, cmp.Or(os.Getenv("GOOGLE_BASE_URL"), googleOpenAIURL), cmp.Or(os.Getenv("GOOGLE_API_KEY"), os.Getenv("GEMINI_API_KEY"), os.Getenv("OPENAI_API_KEY")))
	}
	if id, ok := strings.CutPrefix(name, claudeCodePrefix); ok && id != "" {
		return NewClaudeCode(ctx, id)
	}
	if id, ok := strings.CutPrefix(name, codexPrefix); ok && id != "" {
		return NewCodex(ctx, id)
	}
	if id, ok := strings.CutPrefix(name, antigravityPrefix); ok && id != "" {
		return NewAntigravity(ctx, id)
	}
	if strings.HasPrefix(name, retiredGeminiPrefix) {
		return nil, fmt.Errorf("MODEL=%s used Gemini CLI, which Antigravity CLI replaced: use %s<model id>, with a model from agy models", name, antigravityPrefix)
	}
	if id, ok := strings.CutPrefix(name, ollamaPrefix); ok && id != "" {
		return NewOllama(ctx, id)
	}
	if id, ok := strings.CutPrefix(name, openCodePrefix); ok && id != "" {
		return NewOpenCode(ctx, id)
	}
	if _, ok := prices[name]; !ok {
		return nil, fmt.Errorf("MODEL=%s is not a model TraceBench knows. Use one of these: %s. From your computer instead of a key: %s<model id>, %s<model id>, %s<model id>, %s<model id> or %s<provider/model>. For APIs: %s<model id>, %s<model id>, %s<model id>",
			name, strings.Join(ClaudeModels(), ", "), claudeCodePrefix, codexPrefix, antigravityPrefix, ollamaPrefix, openCodePrefix, openAIPrefix, openRouterPrefix, googlePrefix)
	}
	return NewClaude(ctx, name)
}

func OpenAIWithKey(model, base, key string) (*OpenAI, error) {
	base = strings.TrimRight(cmp.Or(strings.TrimSpace(base), openAIURL), "/")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("base URL must start with http:// or https://")
	}
	return &OpenAI{client: &http.Client{Timeout: openAITimeout}, base: base, key: key, model: model, host: u.Host, wait: time.Second / 2}, nil
}

func ProviderBaseURL(model, customBase string) (id, base string, ok bool) {
	customBase = strings.TrimSpace(customBase)
	if id, ok := strings.CutPrefix(model, openAIPrefix); ok && id != "" {
		return id, cmp.Or(customBase, openAIURL), true
	}
	if id, ok := strings.CutPrefix(model, openRouterPrefix); ok && id != "" {
		return id, cmp.Or(customBase, openRouterURL), true
	}
	if id, ok := strings.CutPrefix(model, googlePrefix); ok && id != "" {
		return id, cmp.Or(customBase, googleOpenAIURL), true
	}
	return "", "", false
}

func IsAPIModel(model string) bool {
	if _, ok := prices[model]; ok {
		return true
	}
	_, _, ok := ProviderBaseURL(model, "")
	return ok
}

var (
	openAIPresets     = []string{"openai/gpt-4.1", "openai/gpt-4.1-mini", "openai/gpt-4o", "openai/gpt-4o-mini", "openai/o3-mini"}
	openRouterPresets = []string{"openrouter/anthropic/claude-sonnet-4", "openrouter/openai/gpt-4o", "openrouter/google/gemini-2.5-pro"}
	googlePresets     = []string{"google/gemini-2.5-flash", "google/gemini-2.5-pro"}
)

func ProviderModels(model, customBase string) []string {
	if model == "" || UsesSession(model) {
		return nil
	}
	if strings.TrimSpace(customBase) != "" {
		return []string{model}
	}
	if _, ok := prices[model]; ok {
		return ClaudeModels()
	}
	if strings.HasPrefix(model, openAIPrefix) {
		return openAIPresets
	}
	if strings.HasPrefix(model, openRouterPrefix) {
		return openRouterPresets
	}
	if strings.HasPrefix(model, googlePrefix) {
		return googlePresets
	}
	return nil
}

func ModelFromKey(model, key, baseURL string) (Model, error) {
	if _, ok := prices[model]; ok {
		return ClaudeWithKey(model, key), nil
	}
	if id, base, ok := ProviderBaseURL(model, baseURL); ok {
		return OpenAIWithKey(id, base, key)
	}
	return nil, errors.New("there is no such model")
}

func CheckModelKey(ctx context.Context, model, key, baseURL string) error {
	if _, ok := prices[model]; ok {
		return CheckKey(ctx, model, key)
	}
	if id, base, ok := ProviderBaseURL(model, baseURL); ok {
		_, err := NewOpenAI(ctx, id, base, key)
		return err
	}
	return errors.New("there is no such model")
}

func NewOpenAI(ctx context.Context, model, base, key string) (*OpenAI, error) {
	base = strings.TrimRight(cmp.Or(base, openAIURL), "/")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("OPENAI_BASE_URL must start with http:// or https://, such as http://localhost:11434/v1")
	}
	if key == "" && base == openAIURL {
		return nil, errors.New("OpenAI needs OPENAI_API_KEY. For another server, set OPENAI_BASE_URL")
	}
	m := &OpenAI{client: &http.Client{Timeout: openAITimeout}, base: base, key: key, model: model, host: u.Host, wait: time.Second / 2}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := m.send(ctx, http.MethodGet, "/models", nil); err != nil {
		var status httpStatus
		if !errors.As(err, &status) || status.code == 401 || status.code == 403 {
			return nil, fmt.Errorf("can't use %s: %w", m.Name(), m.explain(err))
		}
	}
	return m, nil
}

func (m *OpenAI) Name() string {
	if m.base == openAIURL {
		return openAIPrefix + m.model
	}
	return m.host + "/" + m.model
}
func (m *OpenAI) Simulated() bool { return false }

type openAIMessage struct {
	Role       string       `json:"role"`
	Content    *string      `json:"content"`
	ToolCalls  []openAICall `json:"tool_calls,omitempty"`
	ToolCallID string       `json:"tool_call_id,omitempty"`
}

type openAICall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type openAIAnswer struct {
	Model   string `json:"model"`
	Choices []struct {
		FinishReason string          `json:"finish_reason"`
		Message      json.RawMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		In   int      `json:"prompt_tokens"`
		Out  int      `json:"completion_tokens"`
		Cost *float64 `json:"cost"`
		BYOK bool     `json:"is_byok"`
	} `json:"usage"`
	Error json.RawMessage `json:"error"`
}

func (m *OpenAI) Next(ctx context.Context, setup project.Setup, msgs []Message) (Turn, error) {
	body := map[string]any{"model": m.model, "messages": openAIMessages(msgs)}
	if len(setup.Tools) > 0 {
		body["tools"] = openAITools(setup.Tools)
		if !m.noParallel.Load() {
			body["parallel_tool_calls"] = false
		}
	}
	start := time.Now()
	data, err := m.send(ctx, http.MethodPost, "/chat/completions", body)
	var status httpStatus
	if body["parallel_tool_calls"] != nil && errors.As(err, &status) && status.code == 400 && strings.Contains(status.msg, "parallel_tool_calls") {
		m.noParallel.Store(true)
		delete(body, "parallel_tool_calls")
		data, err = m.send(ctx, http.MethodPost, "/chat/completions", body)
	}
	if err != nil {
		return Turn{}, m.explain(err)
	}

	var answer openAIAnswer
	if err := json.Unmarshal(data, &answer); err != nil {
		return Turn{}, unavailable{ModelError{m.host + " didn't answer like OpenAI's API: check OPENAI_BASE_URL"}}
	}
	if len(answer.Choices) == 0 {
		if msg, code := openAIError(answer.Error); msg != "" {
			return Turn{}, m.explain(httpStatus{code: code, msg: msg})
		}
		return Turn{}, unavailable{ModelError{m.host + " didn't answer like OpenAI's API: check OPENAI_BASE_URL"}}
	}
	t := Turn{Model: cmp.Or(answer.Model, m.model), LatencyMs: float64(time.Since(start).Microseconds()) / 1000,
		TokensIn: answer.Usage.In, TokensOut: answer.Usage.Out, CostUnknown: true}
	if c := answer.Usage.Cost; c != nil && !answer.Usage.BYOK && (m.host == "openrouter.ai" || strings.HasSuffix(m.host, ".openrouter.ai")) {
		t.CostUSD, t.CostUnknown = *c, false
	}
	return t, t.readChoice(answer.Choices[0].Message, answer.Choices[0].FinishReason)
}

func (t *Turn) readChoice(raw json.RawMessage, finish string) error {
	var msg struct {
		Content   json.RawMessage
		Refusal   string
		Reasoning json.RawMessage
		Deep      json.RawMessage `json:"reasoning_content"`
		ToolCalls []openAICall    `json:"tool_calls"`
	}
	if json.Unmarshal(raw, &msg) != nil {
		return CaseError{"the model's answer has a shape TraceBench doesn't know"}
	}
	text := message{Content: msg.Content}.read().text
	var thought []string
	for _, raw := range []json.RawMessage{msg.Reasoning, msg.Deep} {
		if s := (message{Content: raw}).read().text; s != "" {
			thought = append(thought, s)
			break
		}
	}
	said := func(s string) { t.Thought = strings.Join(append(thought, s), "\n\n") }

	switch {
	case finish == "content_filter" || msg.Refusal != "" && text == "" && len(msg.ToolCalls) == 0:
		t.Stopped = declined
		said(cmp.Or(msg.Refusal, "The model declined to answer."))
		return nil
	case finish == "length", finish == "error":
		if said(text); text == "" {
			t.Thought = strings.Join(thought, "")
		}
		return CaseError{fmt.Sprintf("the model stopped early (%s)", finish)}
	case len(msg.ToolCalls) > 1:
		return CaseError{severalCalls}
	case len(msg.ToolCalls) == 1:
		f := msg.ToolCalls[0].Function
		if f.Name == "" {
			return CaseError{"the model stopped for a tool without calling one"}
		}
		args, ok := callArgs(f.Arguments)
		if !ok {
			return CaseError{"the model sent invalid arguments for " + f.Name}
		}
		t.Call, t.Text = &Call{Name: f.Name, Args: args}, text
		if text != "" {
			thought = append(thought, text)
		}
	default:
		t.Reply = text
	}
	t.Thought = strings.Join(thought, "\n\n")
	t.native = raw
	return nil
}

func callArgs(raw json.RawMessage) (map[string]any, bool) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		raw = json.RawMessage(text)
	}
	args := map[string]any{}
	if len(bytes.TrimSpace(raw)) == 0 {
		return args, true
	}
	err := decode(string(raw), &args)
	if args == nil {
		args = map[string]any{}
	}
	return args, err == nil
}

func openAIMessages(msgs []Message) []any {
	var out []any
	callID := ""
	for i, m := range msgs {
		switch m.Role {
		case "tool":
			text := m.Content
			if m.Error {
				text = strings.TrimSpace("Error: " + text)
			}
			out = append(out, openAIMessage{Role: "tool", Content: &text, ToolCallID: callID})
		case "assistant":
			if native, ok := m.native.(json.RawMessage); ok {
				var msg struct {
					ToolCalls []openAICall `json:"tool_calls"`
				}
				_ = json.Unmarshal(native, &msg)
				if len(msg.ToolCalls) > 0 {
					callID = msg.ToolCalls[0].ID
				}
				out = append(out, native)
				continue
			}
			var d Decision
			if decode(m.Content, &d) == nil && d.Call != nil {
				callID = fmt.Sprintf("replay%03d", i)
				call := openAICall{ID: callID, Type: "function"}
				call.Function.Name = d.Call.Name
				args := "{}"
				if d.Call.Args != nil {
					args = toJSON(d.Call.Args)
				}
				call.Function.Arguments = json.RawMessage(toJSON(args))
				msg := openAIMessage{Role: "assistant", ToolCalls: []openAICall{call}}
				if d.Text != "" {
					msg.Content = &d.Text
				}
				out = append(out, msg)
			} else if strings.TrimSpace(m.Content) != "" {
				text := m.Content
				out = append(out, openAIMessage{Role: "assistant", Content: &text})
			}
		default:
			out = append(out, openAIMessage{Role: m.Role, Content: &m.Content})
		}
	}
	return out
}

func openAITools(tools []project.Tool) []any {
	var out []any
	for _, t := range tools {
		props, required := schema(t)
		out = append(out, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description,
			"parameters": map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false},
		}})
	}
	return out
}

type httpStatus struct {
	code int
	msg  string
	kind string
}

func (e httpStatus) Error() string { return fmt.Sprintf("%d: %s", e.code, e.msg) }

func openAIError(data json.RawMessage) (msg string, code int) {
	var e struct {
		Message string
		Code    any
	}
	if json.Unmarshal(data, &msg) == nil {
		return msg, 0
	}
	_ = json.Unmarshal(data, &e)
	if n, ok := e.Code.(float64); ok {
		code = int(n)
	}
	return e.Message, code
}

func (m *OpenAI) send(ctx context.Context, method, path string, body any) ([]byte, error) {
	for try := 0; ; try++ {
		data, wait, err := m.once(ctx, method, path, body)
		if err == nil || ctx.Err() != nil {
			return data, cmp.Or(ctx.Err(), err)
		}
		var status httpStatus
		var timeout net.Error
		if errors.Is(err, syscall.ECONNREFUSED) || errors.As(err, &timeout) && timeout.Timeout() {
			return nil, err
		}
		if errors.As(err, &status) && (status.code != 408 && status.code != 409 && status.code != 429 && status.code < 500 ||
			status.kind == "insufficient_quota") || try == openAIRetries || wait > maxRetryAfter {
			return nil, err
		}
		if wait == 0 {
			wait = m.wait << try
			wait += rand.N(wait/4 + 1)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

func (m *OpenAI) once(ctx context.Context, method, path string, body any) (data []byte, wait time.Duration, err error) {
	var reader io.Reader
	if body != nil {
		reader = strings.NewReader(toJSON(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, m.base+path, reader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "TraceBench")
	if m.key != "" {
		req.Header.Set("Authorization", "Bearer "+m.key)
	}
	res, err := m.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	data, err = io.ReadAll(io.LimitReader(res.Body, maxOpenAIAnswer))
	if res.StatusCode == http.StatusOK {
		return data, 0, err
	}
	e := httpStatus{code: res.StatusCode}
	var in struct {
		Error   json.RawMessage
		Message string
		Detail  string
	}
	_ = json.Unmarshal(data, &in)
	e.msg, _ = openAIError(in.Error)
	e.msg = cmp.Or(e.msg, in.Message, in.Detail, excerpt(data), http.StatusText(res.StatusCode))
	var kind struct{ Code string }
	_ = json.Unmarshal(in.Error, &kind)
	e.kind = kind.Code
	return nil, retryAfter(res.Header.Get("Retry-After")), e
}

func retryAfter(v string) time.Duration {
	if s, err := strconv.ParseFloat(v, 64); err == nil && s > 0 && s < 1e6 {
		return time.Duration(s * float64(time.Second))
	}
	if at, err := http.ParseTime(v); err == nil {
		return max(0, time.Until(at))
	}
	return 0
}

func (m *OpenAI) explain(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	var e httpStatus
	if !errors.As(err, &e) {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return unavailable{ModelError{fmt.Sprintf("couldn't reach the model at %s: %v", m.host, err)}}
	}
	switch {
	case e.kind == "context_length_exceeded" || e.code == 413:
		return CaseError{"the conversation is too large for the model"}
	case e.code == 401 || e.code == 403:
		return ModelError{fmt.Sprintf("%s rejected the credentials: check OPENAI_API_KEY (%s)", m.host, e.msg)}
	case e.code == 404:
		return ModelError{fmt.Sprintf("%s doesn't have the model %s, or OPENAI_BASE_URL is wrong (%s)", m.host, m.model, e.msg)}
	case e.code == 429 && e.kind != "insufficient_quota":
		return unavailable{ModelError{fmt.Sprintf("the rate limit of %s was reached: wait a minute and try again (%s)", m.host, e.msg)}}
	case e.code >= 500:
		return unavailable{ModelError{fmt.Sprintf("%s is unavailable or overloaded: try again shortly (%s)", m.host, e.msg)}}
	}
	return ModelError{fmt.Sprintf("%s rejected the request: %s", m.host, e.msg)}
}
