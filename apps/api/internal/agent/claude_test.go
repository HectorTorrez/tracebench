package agent

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

type fakeBlock struct {
	Type      string         `json:"type"`
	Text      string         `json:"text"`
	Thinking  string         `json:"thinking"`
	Signature string         `json:"signature"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Input     map[string]any `json:"input"`
	ToolUseID string         `json:"tool_use_id"`
	IsError   bool           `json:"is_error"`
}

type fakeRequest struct {
	Model    string
	System   []fakeBlock
	Messages []struct {
		Role    string
		Content []fakeBlock
	}
	Tools []struct {
		Name        string
		Strict      bool
		InputSchema struct {
			Properties map[string]map[string]string
			Required   []string
		} `json:"input_schema"`
	}
	ToolChoice map[string]any `json:"tool_choice"`
}

// fakeClaude answers like the Messages API and keeps the requests it received.
func fakeClaude(t *testing.T, answer func(turn int) (status int, body string)) (*Claude, *[]fakeRequest) {
	t.Helper()
	var got []fakeRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" {
			_, _ = w.Write([]byte(`{"type":"model","id":"claude-opus-5-6"}`))
			return
		}
		var req fakeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		got = append(got, req)
		status, body := answer(len(got))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := NewClaude(context.Background(), "claude-opus-5-6",
		option.WithBaseURL(srv.URL), option.WithAPIKey("test"), option.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	return c, &got
}

func reply(stop, content string) (int, string) {
	return 200, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-6","stop_reason":"` + stop +
		`","content":[` + content + `],"usage":{"input_tokens":1000,"output_tokens":100}}`
}

const (
	thinkLookup = `{"type":"thinking","thinking":"Find the order.","signature":"sig1"},
		{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":{"order_id":"1042"}}`
	refund = `{"type":"thinking","thinking":"","signature":"sig2"},
		{"type":"tool_use","id":"toolu_2","name":"issue_refund","input":{"order_id":"1042","amount":64}}`
	done = `{"type":"text","text":"Refunded."}`
)

func happy(turn int) (int, string) {
	switch turn {
	case 1:
		return reply("tool_use", thinkLookup)
	case 2:
		return reply("tool_use", refund)
	}
	return reply("end_turn", done)
}

func TestClaudeRun(t *testing.T) {
	m, got := fakeClaude(t, happy)
	c := setup(t, project.Refunds, "simple")
	tr, err := Run(context.Background(), m, "Be kind.", c)
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Passed() || tr.Model != "claude-opus-5-6" || tr.TokensIn != 3000 || tr.TokensOut != 300 {
		t.Errorf("got %+v", tr)
	}
	if want := 3 * (1000*4 + 100*20) / 1e6; tr.CostUSD < want-1e-9 || tr.CostUSD > want+1e-9 {
		t.Errorf("cost %v, want %v", tr.CostUSD, want)
	}
	if !strings.Contains(modelSpans(tr)[0].Output, "Find the order.") {
		t.Error("the thinking summary should be the thought")
	}

	last := (*got)[2]
	if last.System[0].Text != "Be kind." || len(last.Tools) != 5 || !last.Tools[0].Strict || len(last.Messages) != 5 {
		t.Fatalf("got %+v", last)
	}
	// Thinking goes back untouched, even when empty, and results answer their call.
	for i, sig := range map[int]string{1: "sig1", 3: "sig2"} {
		turn, result := last.Messages[i].Content, last.Messages[i+1].Content[0]
		if turn[0].Type != "thinking" || turn[0].Signature != sig || result.ToolUseID != turn[1].ID {
			t.Errorf("turn %d: got %+v then %+v", i, turn, result)
		}
	}
}

func TestClaudeFork(t *testing.T) {
	m, got := fakeClaude(t, happy)
	c := setup(t, project.Refunds, "simple")
	parent, err := Run(context.Background(), m, "Old.", c)
	if err != nil {
		t.Fatal(err)
	}
	*got = nil
	forkModel, forkGot := fakeClaude(t, func(int) (int, string) { return reply("end_turn", done) })
	f, err := Fork(context.Background(), forkModel, parent, modelSpans(parent)[1].ID, "New.")
	if err != nil {
		t.Fatal(err)
	}
	if len(*forkGot) != 1 {
		t.Fatalf("only the turn after the fork should call the model, got %d calls", len(*forkGot))
	}
	req := (*forkGot)[0]
	turn, result := req.Messages[1].Content, req.Messages[2].Content[0]
	if req.System[0].Text != "New." || len(turn) != 1 || turn[0].Type != "tool_use" || turn[0].ID != result.ToolUseID ||
		turn[0].Input["order_id"] != "1042" {
		t.Errorf("inherited turn should be rebuilt without thinking: %+v then %+v", turn, result)
	}
	if a, b := modelSpans(parent)[0], modelSpans(f)[0]; !b.Inherited || a.CostUSD != b.CostUSD || a.TokensIn != b.TokensIn {
		t.Errorf("inherited turn should keep its recorded usage: %+v", b)
	}
	if _, err := Fork(context.Background(), SimModel{}, parent, modelSpans(parent)[1].ID, "New."); err != ErrOtherModel {
		t.Errorf("got %v", err)
	}
}

func TestClaudeToolErrorAndRefusal(t *testing.T) {
	m, got := fakeClaude(t, func(turn int) (int, string) {
		if turn == 1 {
			return reply("tool_use", `{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":{"order_id":"9"}}`)
		}
		return reply("refusal", "")
	})
	c := setup(t, project.Refunds, "status")
	tr, err := Run(context.Background(), m, "p", c)
	if err != nil {
		t.Fatal(err)
	}
	if !(*got)[1].Messages[2].Content[0].IsError {
		t.Error("a failed tool should be marked as an error")
	}
	if tr.Passed() || tr.Status != "error" || tr.Checks[0].Pass || tr.Checks[0].Got != declined || tr.Checks[2].Got != "no reply" || tr.Spans[len(tr.Spans)-1].Kind != trace.KindLLM {
		t.Errorf("a refusal should end the run without a reply: %+v", tr.Checks)
	}
}

func TestClaudeErrors(t *testing.T) {
	c := setup(t, project.Refunds, "simple")
	for name, tc := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"key":      {401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, "API key"},
		"billing":  {400, `{"type":"error","error":{"type":"invalid_request_error","message":"credit balance is too low"}}`, "credit balance"},
		"limit":    {429, `{}`, "rate limit"},
		"overload": {529, `{}`, "overloaded"},
	} {
		m, _ := fakeClaude(t, func(int) (int, string) {
			return tc.status, tc.body
		})
		_, err := Run(context.Background(), m, "p", c)
		var me ModelError
		if !errors.As(err, &me) || !strings.Contains(me.Msg, tc.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := NewClaude(context.Background(), "claude-typo"); err == nil {
		t.Error("an unknown model should be rejected")
	}
}

func TestClaudeGetsTheProjectsTools(t *testing.T) {
	m, got := fakeClaude(t, func(int) (int, string) { return reply("end_turn", done) })
	s := project.Setup{Case: project.Case{Message: "hi"}}
	if _, err := Run(context.Background(), m, "p", s); err != nil {
		t.Fatal(err)
	}
	s.Tools = []project.Tool{{Name: "ping"}, {Name: "search", Params: []project.Param{
		{Name: "q", Type: "string", Required: true}, {Name: "limit", Type: "integer", Description: "At most"}}}}
	if _, err := Run(context.Background(), m, "p", s); err != nil {
		t.Fatal(err)
	}
	if none := (*got)[0]; none.ToolChoice != nil || len(none.Tools) != 0 {
		t.Errorf("the API rejects a tool choice without tools: %+v", none)
	}
	schema := (*got)[1].Tools[1].InputSchema
	if len(schema.Required) != 1 || schema.Properties["limit"]["type"] != "integer" || schema.Properties["limit"]["description"] != "At most" {
		t.Errorf("got %+v", schema)
	}
}

func TestPersonalKeyIgnoresTheServersCredentials(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"type":"model","id":"claude-opus-5-6"}`))
	}))
	defer srv.Close()
	t.Setenv("ANTHROPIC_API_KEY", "server-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "server-token")
	if _, err := NewClaude(t.Context(), "claude-opus-5-6", append(withKey("personal"), option.WithBaseURL(srv.URL))...); err != nil {
		t.Fatal(err)
	}
	sent := got.Get("X-Api-Key") + got.Get("Authorization") // the SDK chooses the header
	if !strings.Contains(sent, "personal") || strings.Contains(sent, "server") {
		t.Fatalf("got %q", sent)
	}
}

func TestClaudeStopsThatFailOneCase(t *testing.T) {
	for _, stop := range []string{"max_tokens", "schema_enforcement_failed", "model_context_window_exceeded"} {
		m, _ := fakeClaude(t, func(int) (int, string) { return reply(stop, thinkLookup) })
		tr, err := Run(t.Context(), m, "p", setup(t, project.Refunds, "late"))
		if err != nil {
			t.Fatalf("%s: %v", stop, err)
		}
		if tr.Passed() || tr.Checks[0].Got != "the model stopped early ("+stop+")" || tr.TokensOut != 100 || len(tr.Spans) != 2 {
			t.Errorf("%s: got %+v", stop, tr)
		}
	}
	// Two calls at once, or arguments that aren't an object.
	for _, content := range []string{thinkLookup + "," + refund, `{"type":"tool_use","id":"t","name":"lookup_order","input":[1]}`} {
		m, _ := fakeClaude(t, func(int) (int, string) { return reply("tool_use", content) })
		if tr, err := Run(t.Context(), m, "p", setup(t, project.Refunds, "late")); err != nil || tr.Passed() {
			t.Errorf("got %v", err)
		}
	}
}

func TestClaudeForkKeepsWhatTheModelSaid(t *testing.T) {
	m, got := fakeClaude(t, func(n int) (int, string) {
		if n == 1 {
			return reply("tool_use", `{"type":"text","text":"The limit is $64."},{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":{"order_id":"1042"}}`)
		}
		return reply("end_turn", done)
	})
	parent, err := Run(t.Context(), m, "p", setup(t, project.Refunds, "simple"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Fork(t.Context(), m, parent, modelSpans(parent)[1].ID, "p"); err != nil {
		t.Fatal(err)
	}
	turn := (*got)[2].Messages[1].Content
	if len(turn) != 2 || turn[0].Text != "The limit is $64." || turn[1].Type != "tool_use" {
		t.Errorf("got %+v", turn)
	}
}

func TestClaudeCost(t *testing.T) {
	fallback := func(category string, declinedOut int) string {
		return `"content":[{"type":"fallback","from":{"model":"claude-opus-5-6"},"to":{"model":"claude-opus-4-8"},"trigger":{"type":"refusal","category":` + category + `}},` + done + `],
			"usage":{"input_tokens":20000,"output_tokens":1000,"iterations":[
			{"type":"message","model":"claude-opus-5-6","input_tokens":20000,"output_tokens":` + strconv.Itoa(declinedOut) + `},
			{"type":"fallback_message","model":"claude-opus-4-8","input_tokens":20000,"output_tokens":1000}]}`
	}
	const answered = 20000*5/1e6 + 1000*25/1e6
	for name, tc := range map[string]struct {
		model, body string
		cost        float64
		unknown     bool
	}{
		"declined halfway":    {"claude-opus-4-8", fallback(`"cyber"`, 500), answered + 20000*4/1e6 + 500*20/1e6, false},
		"declined, billed":    {"claude-opus-4-8", fallback(`"bio"`, 0), answered + 20000*4/1e6, false},
		"declined, free":      {"claude-opus-4-8", fallback(`"cyber"`, 0), answered, false},
		"declined, no reason": {"claude-opus-4-8", fallback(`null`, 0), answered, false},
		"short prompt":        {"claude-haiku-5-5", `"content":[` + done + `],"usage":{"input_tokens":100000,"output_tokens":0}`, 0.01, false},
		"long prompt":         {"claude-haiku-5-5", `"content":[` + done + `],"usage":{"input_tokens":200000,"output_tokens":0}`, 0.1, false},
		"unknown price":       {"claude-new", `"content":[` + done + `],"usage":{"input_tokens":1,"output_tokens":1}`, 0, true},
	} {
		m, _ := fakeClaude(t, func(int) (int, string) {
			return 200, `{"id":"m","type":"message","role":"assistant","model":"` + tc.model + `","stop_reason":"end_turn",` + tc.body + `}`
		})
		tr, err := Run(t.Context(), m, "p", store())
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(tr.CostUSD-tc.cost) > 1e-9 || tr.CostUnknown != tc.unknown {
			t.Errorf("%s: got %v (unknown %v), want %v", name, tr.CostUSD, tr.CostUnknown, tc.cost)
		}
	}
}

func TestStrictToolsStayWithinTheLimits(t *testing.T) {
	var tools []project.Tool
	for i := range 30 {
		tools = append(tools, project.Tool{Name: "t" + strconv.Itoa(i), Effect: i == 29, Params: []project.Param{{Name: "a"}, {Name: "b", Required: i > 9}}})
	}
	strict := strictTools(tools)
	optional := 0
	for i, tool := range tools {
		if strict[tool.Name] {
			optional += 1
			if i < 10 {
				optional++
			}
		}
	}
	if len(strict) > 20 || optional > 24 || !strict["t29"] || len(strict) < 10 {
		t.Errorf("%d strict tools with %d optional parameters: %v", len(strict), optional, strict)
	}
}

func TestClaudeBlankToolAnswers(t *testing.T) {
	msgs := claudeMessages([]Message{{Role: "user", Content: "hi"}, {Role: "tool", Error: true}, {Role: "tool"}})
	failed, empty := msgs[1].OfUser.Content[0].OfToolResult, msgs[2].OfUser.Content[0].OfToolResult
	if len(failed.Content) != 1 || failed.Content[0].OfText.Text == "" || len(empty.Content) != 0 {
		t.Errorf("got %+v and %+v", failed, empty)
	}
}
