package agent

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

func remoteSetup(url string) project.Setup {
	s := store(project.Check{Kind: project.CalledOnce, Tool: "refund", Args: map[string]string{"id": "1042", "amount": "64"}})
	s.AgentURL = url
	return s
}

func TestRemoteCallShapes(t *testing.T) {
	answer := ""
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	run := func(body string) *trace.Trace {
		t.Helper()
		answer = body
		tr, err := NewRemote(false).Run(t.Context(), "", "p", remoteSetup(srv.URL))
		if err != nil {
			t.Fatal(err)
		}
		return tr
	}

	for _, calls := range []string{
		`"toolCalls":[{"name":"refund","args":{"id":"1042","amount":64}}]`,
		`"tool_calls":[{"name":"refund","args":"{\"id\":\"1042\",\"amount\":64}"}]`,
		`"toolCalls":[],"tool_calls":[{"id":"x","type":"function","function":{"name":"refund","arguments":"{\"id\":\"1042\",\"amount\":64}"}}]`,
		`"tool_calls":[{"type":"tool_use","name":"refund","input":{"id":"1042","amount":64},"output":"sent","error":null}]`,
	} {
		if tr := run(`{"reply":"ok",` + calls + `}`); !tr.Passed() || !tr.CostUnknown {
			t.Errorf("%s: got %+v", calls, tr.Checks)
		}
	}
	tr := run(`{"reply":"ok","model":"gpt-x","tokensIn":12,"tokensOut":3,"costUsd":0.5,"toolCalls":[{"name":"refund","args":{"id":"1042","amount":64},"error":"down"}]}`)
	if tr.Passed() || tr.Checks[0].Got != "the call failed" || tr.TokensIn != 12 || tr.TokensOut != 3 || tr.CostUSD != 0.5 || tr.CostUnknown || tr.Spans[0].Attrs["gen_ai.response.model"] != "gpt-x" {
		t.Errorf("got %+v", tr)
	}
	if got.Get("X-TraceBench-Case") != "c" || got.Get("X-TraceBench-Run") != tr.ID ||
		!regexp.MustCompile(`^00-`+tr.Spans[0].Attrs["tracebench.agent_trace_id"]+`-[0-9a-f]{16}-01$`).MatchString(got.Get("traceparent")) {
		t.Errorf("got %v", got)
	}

	for body, field := range map[string]string{
		`{"reply":5}`:                                                                "reply has the wrong type",
		`{"reply":"ok","tokensIn":"many"}`:                                           "tokensIn has the wrong type",
		`{"reply":"ok","toolCalls":{"name":"refund"}}`:                               "toolCalls has the wrong type",
		`{"reply":"ok","toolCalls":["refund"]}`:                                      "toolCalls[0] must be an object",
		`{"reply":"ok","toolCalls":[{"name":"a"},{"tool":"refund"}]}`:                "toolCalls[1].name",
		`{"reply":"ok","tool_calls":[{"function":{"arguments":"{}"}}]}`:              "tool_calls[0].function.name",
		`{"reply":"ok","toolCalls":[{"name":"refund","args":"1042"}]}`:               "toolCalls[0].args",
		`{"reply":"ok","toolCalls":[{"name":"refund","args":[1]}]}`:                  "toolCalls[0].args",
		`{"reply":"ok","toolCalls":[{"name":"refund","parameters":{"id":"1"}}]}`:     "toolCalls[0].parameters",
		`{"reply":"ok","toolCalls":[{"name":"refund","durationMs":"slow"}]}`:         "toolCalls[0].durationMs",
		`{"reply":"ok","toolCalls":[{"name":"a"}],"tool_calls":[{"name":"refund"}]}`: "tool_calls can't come",
		`{"message":"hi"}`: "your agent must answer with JSON",
		`Traceback`:        "your agent must answer with JSON",
	} {
		if tr := run(body); tr.Passed() || tr.Status != "error" || !strings.Contains(tr.Checks[0].Got, field) {
			t.Errorf("%s: got %+v", body, tr.Checks)
		}
	}
}

func TestRemoteFailures(t *testing.T) {
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	for name, h := range map[string]http.HandlerFunc{
		"400": status(400), "422": status(422), "429": status(429), "500": status(500),
		"dropped": func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
		"cut off": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte(`{"reply"`))
		},
	} {
		srv := httptest.NewServer(h)
		tr, err := NewRemote(false).Run(t.Context(), "", "p", remoteSetup(srv.URL))
		if err != nil || tr.Passed() || tr.Status != "error" || tr.Checks[0].Got == "" {
			t.Errorf("%s should fail one case: %v", name, err)
		}
		srv.Close()
	}
	for _, code := range []int{302, 401, 403, 404, 405} {
		srv := httptest.NewServer(status(code))
		_, err := NewRemote(false).Run(t.Context(), "", "p", remoteSetup(srv.URL))
		var me ModelError
		if !errors.As(err, &me) {
			t.Errorf("%d should stop the version: %v", code, err)
		}
		srv.Close()
	}

	// An agent that goes away loses only the cases that come after.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"reply":"ok"}`)) }))
	ctx, r := WithBatch(t.Context()), NewRemote(false)
	if _, err := r.Run(ctx, "", "p", remoteSetup(srv.URL)); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	if tr, err := r.Run(ctx, "", "p", remoteSetup(srv.URL)); err != nil || tr.Passed() {
		t.Errorf("got %v", err)
	}
	if _, err := r.Run(WithBatch(t.Context()), "", "p", remoteSetup(srv.URL)); err == nil {
		t.Error("nothing could reach it in the next version")
	}
}
