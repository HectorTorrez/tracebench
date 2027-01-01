package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/project"
)

const (
	maxProxyTurnsTry = 32
	minProxyTurnsRun = 64
	proxyTurnsPerRun = 16
)

type modelTokens struct {
	mu  sync.Mutex
	all map[string]*modelGrant
}

type modelGrant struct {
	user      string
	model     agent.Model
	expiresAt time.Time
	used      int
	limit     int
}

func requestOrigin(r *http.Request) string {
	scheme := "http"
	if secure(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) agentDoer(r *http.Request, agentURL string) agent.AgentDoer {
	if s.github == nil || !agent.IsLoopbackURL(agentURL) {
		return nil
	}
	user := userOf(r).ID
	return func(ctx context.Context, req agent.AgentRequest) (agent.AgentAnswer, error) {
		return s.computers.runAgent(ctx, user, req)
	}
}

func (s *Server) grantModel(r *http.Request, preferred agent.Model, limit int) (http.Header, func()) {
	m := preferred
	user := userOf(r).ID
	if (m == nil || m.Simulated()) && s.github != nil {
		if pc := s.computers.of(user); pc != nil && len(pc.models) > 0 {
			m = s.computers.model(user, pc.models[0])
		}
	}
	if m == nil || m.Simulated() {
		return nil, func() {}
	}
	token := "tb_run_" + agent.NewID(24)
	g := &modelGrant{user: user, model: m, expiresAt: time.Now().Add(maxRunTime), limit: max(limit, 1)}
	s.modelTokens.mu.Lock()
	if s.modelTokens.all == nil {
		s.modelTokens.all = map[string]*modelGrant{}
	}
	s.modelTokens.all[token] = g
	s.modelTokens.mu.Unlock()
	headers := http.Header{
		"X-Tracebench-Model-Url":   {requestOrigin(r) + "/v1"},
		"X-Tracebench-Model-Token": {token},
		"X-Tracebench-Model":       {m.Name()},
	}
	revoke := func() {
		s.modelTokens.mu.Lock()
		delete(s.modelTokens.all, token)
		s.modelTokens.mu.Unlock()
	}
	return headers, revoke
}

func (s *Server) takeModelGrant(r *http.Request, consume bool) (*modelGrant, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	token = strings.TrimSpace(token)
	if !ok || token == "" {
		return nil, httpError{http.StatusUnauthorized, "missing model token"}
	}
	now := time.Now()
	s.modelTokens.mu.Lock()
	defer s.modelTokens.mu.Unlock()
	g := s.modelTokens.all[token]
	if g == nil || now.After(g.expiresAt) {
		delete(s.modelTokens.all, token)
		return nil, httpError{http.StatusUnauthorized, "invalid or expired model token"}
	}
	if consume {
		if g.used >= g.limit {
			return nil, httpError{http.StatusTooManyRequests, "this run reached its model turn limit"}
		}
		g.used++
	}
	return g, nil
}

func (s *Server) proxyModels(r *http.Request) (any, error) {
	g, err := s.takeModelGrant(r, false)
	if err != nil {
		return nil, err
	}
	names := []string{g.model.Name()}
	if s.github != nil && g.user != "" {
		if pc := s.computers.of(g.user); pc != nil {
			for _, m := range pc.models {
				if !slices.Contains(names, m) {
					names = append(names, m)
				}
			}
		}
	}
	data := make([]map[string]any, len(names))
	for i, name := range names {
		data[i] = map[string]any{"id": name, "object": "model", "owned_by": "tracebench"}
	}
	return map[string]any{"object": "list", "data": data}, nil
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Tools    []chatTool    `json:"tools"`
	Stream   bool          `json:"stream"`
}

type chatMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	Name       string          `json:"name"`
	ToolCallID string          `json:"tool_call_id"`
	ToolCalls  []chatToolCall  `json:"tool_calls"`
}

type chatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Parameters  struct {
			Properties map[string]struct {
				Type        string `json:"type"`
				Description string `json:"description"`
			} `json:"properties"`
			Required []string `json:"required"`
		} `json:"parameters"`
	} `json:"function"`
}

func readChatContent(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var out []string
		for _, p := range parts {
			if p.Text != "" {
				out = append(out, p.Text)
			}
		}
		return strings.Join(out, "\n")
	}
	return ""
}

func toAgentMessages(in []chatMessage) ([]agent.Message, error) {
	if len(in) == 0 {
		return nil, httpError{http.StatusBadRequest, "messages is required"}
	}
	var systems []string
	var rest []agent.Message
	callNames := map[string]string{}
	for _, m := range in {
		text := readChatContent(m.Content)
		switch m.Role {
		case "system", "developer":
			if text != "" {
				systems = append(systems, text)
			}
		case "assistant":
			if len(m.ToolCalls) > 0 {
				tc := m.ToolCalls[0]
				if tc.ID != "" && tc.Function.Name != "" {
					callNames[tc.ID] = tc.Function.Name
				}
				args := map[string]any{}
				if tc.Function.Arguments != "" {
					_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
				}
				raw, _ := json.Marshal(agent.Decision{Text: text, Call: &agent.Call{Name: tc.Function.Name, Args: args}})
				rest = append(rest, agent.Message{Role: "assistant", Content: string(raw)})
			} else {
				rest = append(rest, agent.Message{Role: "assistant", Content: text})
			}
		case "tool":
			rest = append(rest, agent.Message{Role: "tool", Name: cmp.Or(m.Name, callNames[m.ToolCallID]), Content: text})
		default:
			rest = append(rest, agent.Message{Role: "user", Content: text})
		}
	}
	if len(rest) == 0 {
		return nil, httpError{http.StatusBadRequest, "at least one non-system message is required"}
	}
	sys := strings.Join(systems, "\n\n")
	if sys == "" {
		sys = "You are a helpful assistant."
	}
	return append([]agent.Message{{Role: "system", Content: sys}}, rest...), nil
}

func toProjectTools(in []chatTool) []project.Tool {
	if len(in) == 0 {
		return nil
	}
	out := make([]project.Tool, 0, len(in))
	for _, t := range in {
		if t.Function.Name == "" {
			continue
		}
		req := map[string]bool{}
		for _, r := range t.Function.Parameters.Required {
			req[r] = true
		}
		names := make([]string, 0, len(t.Function.Parameters.Properties))
		for name := range t.Function.Parameters.Properties {
			names = append(names, name)
		}
		slices.Sort(names)
		params := make([]project.Param, 0, len(names))
		for _, name := range names {
			prop := t.Function.Parameters.Properties[name]
			params = append(params, project.Param{
				Name:        name,
				Type:        cmp.Or(prop.Type, "string"),
				Description: prop.Description,
				Required:    req[name],
			})
		}
		out = append(out, project.Tool{
			Name:        t.Function.Name,
			Description: t.Function.Description,
			Params:      params,
		})
	}
	return out
}

func writeOpenAIError(w http.ResponseWriter, r *http.Request, code int, msg string) {
	writeJSON(w, r, code, map[string]any{"error": map[string]any{"message": msg, "type": "api_error"}})
}

func (s *Server) proxyChat(w http.ResponseWriter, r *http.Request) {
	g, err := s.takeModelGrant(r, true)
	if err != nil {
		var he httpError
		if errors.As(err, &he) {
			writeOpenAIError(w, r, he.code, he.msg)
			return
		}
		writeOpenAIError(w, r, http.StatusUnauthorized, err.Error())
		return
	}
	var in chatRequest
	if err := decode(r, &in); err != nil {
		var he httpError
		if errors.As(err, &he) {
			writeOpenAIError(w, r, he.code, he.msg)
			return
		}
		writeOpenAIError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	msgs, err := toAgentMessages(in.Messages)
	if err != nil {
		var he httpError
		if errors.As(err, &he) {
			writeOpenAIError(w, r, he.code, he.msg)
			return
		}
		writeOpenAIError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	m := g.model
	requested := strings.TrimSpace(in.Model)
	if requested != "" && requested != "default" && requested != m.Name() && s.github != nil && g.user != "" && agent.UsesSession(requested) {
		if pc := s.computers.of(g.user); pc != nil && slices.Contains(pc.models, requested) {
			m = s.computers.model(g.user, requested)
		}
	}
	tools := toProjectTools(in.Tools)
	turn, err := m.Next(r.Context(), project.Setup{Tools: tools}, msgs)
	if err != nil {
		writeOpenAIError(w, r, http.StatusBadGateway, err.Error())
		return
	}
	id := "chatcmpl-" + agent.NewID(12)
	created := time.Now().Unix()
	modelName := cmp.Or(turn.Model, m.Name())
	finish := "stop"
	msg := map[string]any{"role": "assistant", "content": turn.Reply}
	var toolCalls []map[string]any
	if turn.Call != nil {
		finish = "tool_calls"
		callID := "call_" + agent.NewID(8)
		args := turn.Call.Args
		if args == nil {
			args = map[string]any{}
		}
		argsJSON, _ := json.Marshal(args)
		toolCalls = []map[string]any{{
			"id":   callID,
			"type": "function",
			"function": map[string]any{
				"name":      turn.Call.Name,
				"arguments": string(argsJSON),
			},
		}}
		if turn.Text != "" {
			msg["content"] = turn.Text
		} else {
			msg["content"] = nil
		}
		msg["tool_calls"] = toolCalls
	}
	usage := map[string]any{
		"prompt_tokens":     turn.TokensIn,
		"completion_tokens": turn.TokensOut,
		"total_tokens":      turn.TokensIn + turn.TokensOut,
	}
	if !turn.CostUnknown {
		usage["cost_usd"] = turn.CostUSD
	}
	if in.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		delta := map[string]any{"role": "assistant"}
		if toolCalls != nil {
			streamCalls := make([]map[string]any, len(toolCalls))
			for i, tc := range toolCalls {
				streamCalls[i] = map[string]any{"index": i, "id": tc["id"], "type": tc["type"], "function": tc["function"]}
			}
			delta["tool_calls"] = streamCalls
			if turn.Text != "" {
				delta["content"] = turn.Text
			}
		} else {
			delta["content"] = turn.Reply
		}
		first, _ := json.Marshal(map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": created, "model": modelName,
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": nil}},
		})
		last, _ := json.Marshal(map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": created, "model": modelName,
			"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": finish}},
			"usage":   usage,
		})
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: [DONE]\n\n", first, last)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   modelName,
		"choices": []map[string]any{{"index": 0, "message": msg, "finish_reason": finish}},
		"usage":   usage,
	})
}
