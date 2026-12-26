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
	openAIPrefix = "openai/"
	openAIURL    = "https://api.openai.com/v1"
	// Models on a laptop can take minutes.
	openAITimeout   = 10 * time.Minute
	openAIRetries   = 4
	maxRetryAfter   = time.Minute
	maxOpenAIAnswer = 16 << 20
)

// OpenAI talks to any server with OpenAI's Chat Completions API, such as OpenAI itself,
// Ollama, OpenRouter or vLLM.
type OpenAI struct {
	client           *http.Client
	base, key, model string
	host             string
	wait             time.Duration // before the first retry
	// Some models reject parallel_tool_calls instead of ignoring it.
	noParallel atomic.Bool
}

// NewModel returns the model for a MODEL setting: empty is the simulated one. Credentials
// come from the environment, and wrong ones fail here.
func NewModel(ctx context.Context, name string) (Model, error) {
	if name == "" {
		return SimModel{}, nil
	}
	if id, ok := strings.CutPrefix(name, openAIPrefix); ok && id != "" {
		return NewOpenAI(ctx, id, os.Getenv("OPENAI_BASE_URL"), os.Getenv("OPENAI_API_KEY"))
	}
	if id, ok := strings.CutPrefix(name, claudeCodePrefix); ok && id != "" {
		return NewClaudeCode(ctx, id)
	}
	if id, ok := strings.CutPrefix(name, codexPrefix); ok && id != "" {
		return NewCodex(ctx, id)
	}
	if _, ok := prices[name]; !ok {
		return nil, fmt.Errorf("MODEL=%s is not a model TraceBench knows. Use one of these: %s. With your Claude or ChatGPT plan instead of a key: %s<model id> or %s<model id>. For OpenAI, Ollama, OpenRouter, vLLM and similar: %s<model id>",
			name, strings.Join(ClaudeModels(), ", "), claudeCodePrefix, codexPrefix, openAIPrefix)
	}
	return NewClaude(ctx, name)
}

// NewOpenAI checks that the server answers and takes the key, which is free. A local
// server may need no key.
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
	// Not every server lists its models, or lists all of them, so only the key counts here.
	// A wrong model is reported when it is used.
	if _, err := m.send(ctx, http.MethodGet, "/models", nil); err != nil {
		var status httpStatus
		if !errors.As(err, &status) || status.code == 401 || status.code == 403 {
			return nil, fmt.Errorf("can't use %s: %w", m.Name(), m.explain(err))
		}
	}
	return m, nil
}

// Name says where the model runs, because the same name elsewhere can be another model.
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
		Name string `json:"name"`
		// A JSON object inside a string, although some servers send the object itself.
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
	// Some gateways answer 200 with an error inside.
	Error json.RawMessage `json:"error"`
}

func (m *OpenAI) Next(ctx context.Context, setup project.Setup, msgs []Message) (Turn, error) {
	body := map[string]any{"model": m.model, "messages": openAIMessages(msgs)}
	if len(setup.Tools) > 0 {
		body["tools"] = openAITools(setup.Tools)
		if !m.noParallel.Load() {
			// A Decision holds one call, so every step of a run can be replayed and forked.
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
	// OpenRouter says what it charged, in dollars. Elsewhere nobody does, and with a key of
	// your own from another provider, that provider charges apart.
	if c := answer.Usage.Cost; c != nil && !answer.Usage.BYOK && (m.host == "openrouter.ai" || strings.HasSuffix(m.host, ".openrouter.ai")) {
		t.CostUSD, t.CostUnknown = *c, false
	}
	return t, t.readChoice(answer.Choices[0].Message, answer.Choices[0].FinishReason)
}

func (t *Turn) readChoice(raw json.RawMessage, finish string) error {
	var msg struct {
		Content   json.RawMessage
		Refusal   string
		Reasoning json.RawMessage // OpenRouter and Ollama
		Deep      json.RawMessage `json:"reasoning_content"` // DeepSeek and vLLM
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
		// parallel_tool_calls is off, but some servers ignore it. Running only the first call
		// would hide the others from the checks.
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
	// Reasoning models expect their own fields back, so the message returns as it came.
	t.native = raw
	return nil
}

// callArgs reads the arguments of a call: an object, or the same inside a string. A call
// without arguments may have neither.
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
	if args == nil { // null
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
			if m.Error { // there is no field for this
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
			// Either an inherited fork tool call, or a plain assistant turn from multi-turn history.
			var d Decision
			if decode(m.Content, &d) == nil && d.Call != nil {
				callID = fmt.Sprintf("replay%03d", i) // nine letters and digits, which Mistral demands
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

// httpStatus is an answer that isn't a success.
type httpStatus struct {
	code int
	msg  string // what the server says
	kind string // its code for the error
}

func (e httpStatus) Error() string { return fmt.Sprintf("%d: %s", e.code, e.msg) }

// openAIError reads the error of a response and, when it has one, its status code.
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

// send makes a request and tries again when that can help.
func (m *OpenAI) send(ctx context.Context, method, path string, body any) ([]byte, error) {
	for try := 0; ; try++ {
		data, wait, err := m.once(ctx, method, path, body)
		if err == nil || ctx.Err() != nil {
			return data, cmp.Or(ctx.Err(), err)
		}
		var status httpStatus
		var timeout net.Error
		if errors.Is(err, syscall.ECONNREFUSED) || errors.As(err, &timeout) && timeout.Timeout() {
			return nil, err // nothing is running there, or it would take as long again
		}
		if errors.As(err, &status) && (status.code != 408 && status.code != 409 && status.code != 429 && status.code < 500 ||
			status.kind == "insufficient_quota") || try == openAIRetries || wait > maxRetryAfter {
			return nil, err
		}
		if wait == 0 {
			wait = m.wait << try
			wait += rand.N(wait/4 + 1) // the cases of a version start together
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
		Message string // vLLM
		Detail  string // FastAPI
	}
	_ = json.Unmarshal(data, &in)
	e.msg, _ = openAIError(in.Error)
	e.msg = cmp.Or(e.msg, in.Message, in.Detail, excerpt(data), http.StatusText(res.StatusCode))
	var kind struct{ Code string }
	_ = json.Unmarshal(in.Error, &kind)
	e.kind = kind.Code
	return nil, retryAfter(res.Header.Get("Retry-After")), e
}

// retryAfter reads both forms of the header: seconds and a date.
func retryAfter(v string) time.Duration {
	if s, err := strconv.ParseFloat(v, 64); err == nil && s > 0 && s < 1e6 {
		return time.Duration(s * float64(time.Second))
	}
	if at, err := http.ParseTime(v); err == nil {
		return max(0, time.Until(at))
	}
	return 0
}

// explain turns a failed request into an error that is useful to show.
func (m *OpenAI) explain(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	var e httpStatus
	if !errors.As(err, &e) {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the rest repeats the address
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
