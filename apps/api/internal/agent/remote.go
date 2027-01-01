package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

const (
	remoteTimeout = 2 * time.Minute
	maxAnswer     = 1 << 20
	maxCalls      = 200
)

type Remote struct {
	client  *http.Client
	timeout time.Duration
}

func NewRemote(publicOnly bool) *Remote {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if publicOnly {
		dialer.Control = func(_, address string, _ syscall.RawConn) error { return checkPublic(address) }
	}
	return &Remote{timeout: remoteTimeout, client: &http.Client{
		Transport: &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConnsPerHost: 8, IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

var errPrivate = errors.New("this address is not public")

var notPublic = func() (out []netip.Prefix) {
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4",
		"::/96", "64:ff9b::/96", "64:ff9b:1::/48", "2001::/32", "2002::/16", "fec0::/10"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

func checkPublic(address string) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return errPrivate
	}
	ip := ap.Addr().Unmap().WithZone("")
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(ip) }) {
		return errPrivate
	}
	return nil
}

type remoteCall struct {
	name       string
	args       map[string]any
	result     string
	err        string
	durationMs float64
}

type remoteAnswer struct {
	reply     string
	calls     []remoteCall
	model     string
	tokensIn  int
	tokensOut int
	costUSD   *float64
}

func IsLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && !ip.Is4In6() && ip.IsLoopback()
}

type AgentDoer func(ctx context.Context, req AgentRequest) (AgentAnswer, error)

func RunLocalAgent(ctx context.Context, req AgentRequest) AgentAnswer {
	out := AgentAnswer{ID: req.ID}
	if !IsLoopbackURL(req.URL) {
		out.Error = "the connected computer only reaches localhost agents"
		return out
	}
	limited, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()
	var connected atomic.Bool
	limited = httptrace.WithClientTrace(limited, &httptrace.ClientTrace{GotConn: func(c httptrace.GotConnInfo) { connected.Store(!c.Reused) }})
	httpReq, err := http.NewRequestWithContext(limited, http.MethodPost, req.URL, strings.NewReader(toJSON(req.Payload)))
	if err != nil {
		out.Error = "the agent URL is not valid"
		return out
	}
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("User-Agent", "TraceBench")
	if req.Key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+req.Key)
	}
	client := &http.Client{
		Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext, TLSHandshakeTimeout: 10 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(httpReq)
	if err != nil {
		out.Connected = connected.Load()
		out.TimedOut = ctx.Err() == nil && errors.Is(limited.Err(), context.DeadlineExceeded)
		out.Error = err.Error()
		return out
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	out.Status = res.StatusCode
	out.Body = string(data)
	if err != nil {
		out.TimedOut = ctx.Err() == nil && errors.Is(limited.Err(), context.DeadlineExceeded)
		out.Error = err.Error()
	}
	return out
}

func (r *Remote) Run(ctx context.Context, key, prompt string, setup project.Setup) (*trace.Trace, error) {
	return r.RunWith(ctx, key, prompt, setup, nil, nil)
}

func (r *Remote) RunWith(ctx context.Context, key, prompt string, setup project.Setup, extra http.Header, do AgentDoer) (*trace.Trace, error) {
	u, err := url.Parse(setup.AgentURL)
	if err != nil {
		return nil, ModelError{"the agent URL is not valid"}
	}
	c := setup.Case
	t := newTrace(prompt, setup, "agent at "+u.Host)
	worked := answered(ctx)
	agentTrace, parent := NewID(16), NewID(8)
	began := time.Now()
	payload := map[string]any{"message": c.Message, "prompt": prompt}
	if len(c.History) > 0 {
		payload["history"] = c.History
	}
	headers := http.Header{
		"Traceparent":       {"00-" + agentTrace + "-" + parent + "-01"},
		"X-Tracebench-Case": {c.ID},
		"X-Tracebench-Run":  {t.ID},
	}
	for k, vals := range extra {
		for _, v := range vals {
			headers.Set(k, v)
		}
	}
	var answer remoteAnswer
	if do != nil {
		answer, err = r.askVia(ctx, setup.AgentURL, key, payload, headers, do)
	} else {
		answer, err = r.ask(ctx, setup.AgentURL, key, payload, headers)
	}
	took := float64(time.Since(began).Microseconds()) / 1000
	attrs := map[string]string{"tracebench.agent_trace_id": agentTrace}
	if err != nil {
		reason, one := caseReason(err, worked.Load())
		if !one || ctx.Err() != nil {
			return nil, err
		}
		failed(t, reason, took)
		t.Spans[0].Attrs = attrs
		return t, nil
	}
	worked.Store(true)

	root := trace.Span{ID: NewID(8), Name: "agent", Kind: trace.KindAgent, Status: "ok", Input: c.Message, Output: answer.reply, Attrs: attrs,
		TokensIn: answer.tokensIn, TokensOut: answer.tokensOut, CostUnknown: answer.costUSD == nil}
	if answer.costUSD != nil {
		root.CostUSD = *answer.costUSD
	}
	if answer.model != "" {
		attrs["gen_ai.response.model"] = answer.model
	}
	var spans []trace.Span
	var calls []effect
	const step = 0.001
	clock := step
	for _, in := range answer.calls {
		s := trace.Span{ID: NewID(8), ParentID: root.ID, Name: in.name, Kind: trace.KindTool, Status: "ok",
			StartMs: clock, EndMs: max(clock, min(clock+in.durationMs, took)), Input: toJSON(in.args), Output: in.result}
		if in.err != "" {
			s.Status, s.Output = "error", in.err
		}
		calls = append(calls, effect{tool: in.name, args: in.args, turnID: s.ID, failed: in.err != ""})
		clock = s.EndMs + step
		spans = append(spans, s)
	}
	end := trace.Span{ID: NewID(8), ParentID: root.ID, Name: "reply", Kind: trace.KindOther, Status: "ok", StartMs: clock, EndMs: max(clock, took), Output: answer.reply}
	root.EndMs = end.EndMs
	t.Spans = append(append([]trace.Span{root}, spans...), end)
	t.Checks = scoreWithMetrics(setup, calls, end.ID, end.Output, runMetrics{
		steps:       len(calls),
		durationMs:  root.EndMs,
		costUSD:     root.CostUSD,
		costUnknown: root.CostUnknown,
	})
	evaluateJudges(ctx, nil, setup, t)
	t.Summarize()
	t.TokensIn, t.TokensOut, t.CostUSD, t.CostUnknown = root.TokensIn, root.TokensOut, root.CostUSD, root.CostUnknown
	return t, nil
}

func (r *Remote) askVia(ctx context.Context, agentURL, key string, payload map[string]any, headers http.Header, do AgentDoer) (remoteAnswer, error) {
	var none remoteAnswer
	flat := make(map[string]string, len(headers))
	for k, vals := range headers {
		if len(vals) > 0 {
			flat[k] = vals[0]
		}
	}
	res, err := do(ctx, AgentRequest{ID: NewID(16), URL: agentURL, Key: key, Payload: payload, Headers: flat})
	if err != nil {
		return none, err
	}
	if res.Status == 0 {
		switch {
		case ctx.Err() != nil:
			return none, ctx.Err()
		case res.TimedOut:
			return none, CaseError{"the agent didn't answer in time"}
		case res.Connected:
			return none, CaseError{"the agent closed the connection without answering"}
		}
		return none, unavailable{ModelError{"couldn't reach your agent: check that it is running and its URL is right"}}
	}
	data := []byte(res.Body)
	switch {
	case ctx.Err() != nil:
		return none, ctx.Err()
	case res.TimedOut:
		return none, CaseError{"the agent didn't answer in time"}
	case res.Status == 401 || res.Status == 403:
		return none, ModelError{fmt.Sprintf("your agent answered %d: check the key saved for it", res.Status)}
	case res.Status == 404 || res.Status == 405:
		return none, wrongStatus(res.Status)
	case res.Status >= 400:
		return none, CaseError{fmt.Sprintf("the agent answered %d: %s", res.Status, cmp.Or(excerpt(data), http.StatusText(res.Status)))}
	case res.Status != 200:
		return none, wrongStatus(res.Status)
	case res.Error != "":
		return none, CaseError{"your agent's answer was cut off"}
	case len(data) > maxAnswer:
		return none, CaseError{"your agent's answer is larger than 1 MB"}
	}
	return readAnswer(data)
}

func (r *Remote) ask(ctx context.Context, agentURL, key string, body any, headers http.Header) (remoteAnswer, error) {
	var none remoteAnswer
	limited, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	var connected atomic.Bool
	limited = httptrace.WithClientTrace(limited, &httptrace.ClientTrace{GotConn: func(c httptrace.GotConnInfo) { connected.Store(!c.Reused) }})
	req, err := http.NewRequestWithContext(limited, http.MethodPost, agentURL, strings.NewReader(toJSON(body)))
	if err != nil {
		return none, ModelError{"the agent URL is not valid"}
	}
	req.Header = headers
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "TraceBench")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	timedOut := func() bool { return ctx.Err() == nil && errors.Is(limited.Err(), context.DeadlineExceeded) }
	res, err := r.client.Do(req)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return none, ctx.Err()
		case errors.Is(err, errPrivate):
			return none, ModelError{"your agent's URL must lead to a public address"}
		case timedOut():
			return none, CaseError{"the agent didn't answer in time"}
		case connected.Load():
			return none, CaseError{"the agent closed the connection without answering"}
		}
		return none, unavailable{ModelError{"couldn't reach your agent: check that it is running and its URL is right"}}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	switch {
	case ctx.Err() != nil:
		return none, ctx.Err()
	case timedOut():
		return none, CaseError{"the agent didn't answer in time"}
	case res.StatusCode == 401 || res.StatusCode == 403:
		return none, ModelError{fmt.Sprintf("your agent answered %d: check the key saved for it", res.StatusCode)}
	case res.StatusCode == 404 || res.StatusCode == 405:
		return none, wrongStatus(res.StatusCode)
	case res.StatusCode >= 400:
		return none, CaseError{fmt.Sprintf("the agent answered %d: %s", res.StatusCode, cmp.Or(excerpt(data), http.StatusText(res.StatusCode)))}
	case res.StatusCode != 200:
		return none, wrongStatus(res.StatusCode)
	case err != nil:
		return none, CaseError{"your agent's answer was cut off"}
	case len(data) > maxAnswer:
		return none, CaseError{"your agent's answer is larger than 1 MB"}
	}
	return readAnswer(data)
}

func wrongStatus(code int) error {
	return ModelError{fmt.Sprintf("your agent answered %d instead of 200", code)}
}

func readAnswer(data []byte) (remoteAnswer, error) {
	var out remoteAnswer
	var in struct {
		Reply     *string           `json:"reply"`
		Camel     []json.RawMessage `json:"toolCalls"`
		Snake     []json.RawMessage `json:"tool_calls"`
		Model     string            `json:"model"`
		TokensIn  int               `json:"tokensIn"`
		TokensOut int               `json:"tokensOut"`
		CostUSD   *float64          `json:"costUsd"`
	}
	err := json.Unmarshal(data, &in)
	var wrong *json.UnmarshalTypeError
	switch {
	case errors.As(err, &wrong) && wrong.Field != "":
		return out, badField(wrong.Field, "has the wrong type ("+wrong.Value+")")
	case err != nil || in.Reply == nil:
		return out, CaseError{`your agent must answer with JSON like {"reply": "…", "toolCalls": []}`}
	case in.TokensIn < 0:
		return out, badField("tokensIn", "can't be negative")
	case in.TokensOut < 0:
		return out, badField("tokensOut", "can't be negative")
	case in.CostUSD != nil && *in.CostUSD < 0:
		return out, badField("costUsd", "can't be negative")
	case len(in.Camel) > 0 && len(in.Snake) > 0:
		return out, badField("tool_calls", "can't come together with toolCalls")
	}
	field, calls := "toolCalls", in.Camel
	if len(in.Snake) > 0 {
		field, calls = "tool_calls", in.Snake
	}
	if len(calls) > maxCalls {
		return out, CaseError{fmt.Sprintf("your agent reported more than %d tool calls", maxCalls)}
	}
	out = remoteAnswer{reply: strings.TrimSpace(*in.Reply), model: in.Model, tokensIn: in.TokensIn, tokensOut: in.TokensOut, costUSD: in.CostUSD}
	for i, raw := range calls {
		c, err := readCall(fmt.Sprintf("%s[%d]", field, i), raw)
		if err != nil {
			return remoteAnswer{}, err
		}
		out.calls = append(out.calls, c)
	}
	return out, nil
}

func badField(field, problem string) error {
	return CaseError{fmt.Sprintf("your agent's answer: %s %s", field, problem)}
}

func readCall(at string, raw json.RawMessage) (c remoteCall, err error) {
	object := func(at string, raw json.RawMessage) (map[string]json.RawMessage, error) {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || fields == nil {
			return nil, badField(at, "must be an object")
		}
		out := map[string]json.RawMessage{}
		for k, v := range fields {
			if string(v) != "null" {
				out[strings.ToLower(k)] = v
			}
		}
		return out, nil
	}
	fields, err := object(at, raw)
	if err != nil {
		return c, err
	}
	call, inside := fields, at
	if f, ok := fields["function"]; ok {
		inside = at + ".function"
		if call, err = object(inside, f); err != nil {
			return c, err
		}
	}
	if json.Unmarshal(call["name"], &c.name) != nil || strings.TrimSpace(c.name) == "" {
		return c, badField(inside+".name", "must be the name of the tool")
	}
	c.args = map[string]any{}
	found := false
	for _, k := range []string{"args", "arguments", "input"} {
		if v, ok := call[k]; ok {
			if c.args, found = callArgs(v); !found {
				return c, badField(inside+"."+k, "must be an object, or the same as a JSON string")
			}
			break
		}
	}
	if !found {
		for _, k := range slices.Sorted(maps.Keys(call)) {
			if k != "result" && k != "output" && k != "error" && call[k][0] == '{' {
				return c, badField(inside+"."+k, "is not a field TraceBench knows: put the arguments in args")
			}
		}
	}
	if v := fields["error"]; string(v) != "false" {
		c.err = strings.TrimSpace(formatResult(v))
	}
	result := fields["result"]
	if result == nil {
		result = fields["output"]
	}
	c.result = formatResult(result)
	if v, ok := fields["durationms"]; ok && json.Unmarshal(v, &c.durationMs) != nil {
		return c, badField(at+".durationMs", "must be a number")
	}
	return c, nil
}

func excerpt(data []byte) string {
	s := strings.TrimSpace(strings.ToValidUTF8(string(data), ""))
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}
