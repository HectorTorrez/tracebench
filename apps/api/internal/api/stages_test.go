package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

// A forecast agent that gave up after a timeout, with OpenTelemetry's message format.
const failedTrace = `{"resourceSpans":[{"scopeSpans":[{"spans":[
 {"traceId":"AB02","spanId":"01","name":"invoke_agent weather","startTimeUnixNano":"1700000000000000000","endTimeUnixNano":"1700000001000000000",
  "attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"invoke_agent"}}]},
 {"traceId":"AB02","spanId":"02","parentSpanId":"01","name":"chat","startTimeUnixNano":"1700000000100000000","endTimeUnixNano":"1700000000200000000",
  "attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"chat"}},
   {"key":"gen_ai.system_instructions","value":{"stringValue":"[{\"type\":\"text\",\"content\":\"You tell the weather.\"}]"}},
   {"key":"gen_ai.input.messages","value":{"stringValue":"[{\"role\":\"user\",\"parts\":[{\"type\":\"text\",\"content\":\"Rain in Lima?\"}]}]"}},
   {"key":"gen_ai.output.messages","value":{"stringValue":"[{\"role\":\"assistant\",\"parts\":[{\"type\":\"tool_call\",\"name\":\"get.forecast\",\"arguments\":{}}]}]"}}]},
 {"traceId":"AB02","spanId":"03","parentSpanId":"01","name":"execute_tool get.forecast","startTimeUnixNano":"1700000000300000000","endTimeUnixNano":"1700000000900000000","status":{"code":2,"message":"timed out"},
  "attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"execute_tool"}},{"key":"gen_ai.tool.call.arguments","value":{"stringValue":"{\"city\":\"Lima\",\"days\":2}"}}]}
]}]}]}`

type fullBench struct {
	benchBody
	Origins     map[string]trace.Trace
	HasAgentKey bool
}

func TestReceivedFailureBecomesACase(t *testing.T) {
	h := newServer(t)
	do(t, h, "POST", "/v1/traces", failedTrace, 200, nil)
	var d agent.Draft
	do(t, h, "GET", "/api/traces/ab02/case", "", 200, &d)
	if d.Message != "Rain in Lima?" || d.Prompt != "You tell the weather." || len(d.Tools) != 1 || d.Tools[0].Name != "get_forecast" {
		t.Fatalf("got %+v", d)
	}
	if r := d.Tools[0].Responses[0]; !r.Error || r.Result != "timed out" || r.When["city"] != "Lima" || r.When["days"] != "2" {
		t.Fatalf("got %+v", r)
	}

	var p project.Project
	do(t, h, "POST", "/api/traces/ab02/case", `{"name":"Weather","case":{"title":"Rain","message":"Rain in Lima?","checks":[{"kind":"replies"}]}}`, 200, &p)
	var b fullBench
	do(t, h, "GET", "/api/projects/"+p.ID, "", 200, &b)
	if len(b.Project.Cases) != 1 || b.Project.Prompt != "You tell the weather." {
		t.Fatalf("got %+v", b.Project)
	}
	origin, ok := b.Origins[b.Project.Cases[0].ID]
	if !ok || origin.ID != "ab02" || origin.Passed() || len(origin.Checks) != 1 {
		t.Fatalf("the failure should show up as failed: %+v", b.Origins)
	}

	// Into a project that exists: its other tools and cases stay.
	do(t, h, "POST", "/api/traces/ab02/case", `{"projectId":"refunds","case":{"title":"Rain","message":"Rain?","checks":[{"kind":"called","tool":"get_forecast"}]}}`, 200, &p)
	if len(p.Cases) != 9 || p.Tools[len(p.Tools)-1].Name != "get_forecast" {
		t.Fatalf("got %d cases", len(p.Cases))
	}
	do(t, h, "POST", "/api/traces/ab02/case", `{"projectId":"refunds","case":{"title":"Rain","message":"Rain?"}}`, 400, nil)
	do(t, h, "GET", refunds, "", 200, &b)
	do(t, h, "GET", "/api/traces/"+b.Versions[0].Results["late"].ID+"/case", "", 422, nil)
}

func TestExternalAgent(t *testing.T) {
	var got struct{ Message, Prompt string }
	auth, status, answer := "", 200, `{"reply":"No rain.","toolCalls":[{"name":"get_forecast","args":{"city":"Lima"},"result":{"rain":0}},{"name":"log","error":"down"},{"name":"bye"}]}`
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	h := newServer(t)
	var p project.Project
	do(t, h, "POST", "/api/projects", `{"name":"Weather"}`, 200, &p)
	at := "/api/projects/" + p.ID
	p.AgentURL, p.Revision = external.URL, 0
	p.Tools = []project.Tool{{Name: "get_forecast", Params: []project.Param{{Name: "city", Type: "string"}}, Responses: []project.Response{{}}}}
	p.Cases = []project.Case{{ID: "a", Title: "A", Message: "Rain?", Checks: []project.Check{
		{Kind: project.CalledOnce, Tool: "get_forecast", Args: map[string]string{"city": "lima"}}, {Kind: project.ReplyContains, Text: "no rain"}}}}
	do(t, h, "PUT", at, body(t, p), 200, nil)
	do(t, h, "PUT", at+"/agent-key", `{"key":"s3cret"}`, 200, nil)
	do(t, h, "POST", at+"/versions", `{"text":""}`, 200, nil)
	var b fullBench
	do(t, h, "GET", at, "", 200, &b)
	run := b.Versions[0].Results["a"]
	if !run.Passed() || run.SetupKey != b.Keys["a"] || got.Message != "Rain?" || auth != "Bearer s3cret" || !b.HasAgentKey {
		t.Fatalf("got %+v, sent %+v with %q", run.Checks, got, auth)
	}
	var full trace.Trace
	do(t, h, "GET", "/api/traces/"+run.ID, "", 200, &full)
	if len(full.Spans) != 5 || full.Spans[1].Output != `{"rain":0}` || full.Spans[2].Status != "error" || full.Spans[3].Name != "bye" || strings.Contains(body(t, full), "s3cret") {
		t.Fatalf("got %+v", full.Spans)
	}
	do(t, h, "POST", "/api/traces/"+run.ID+"/fork", `{"spanId":"`+full.Spans[2].ID+`","prompt":"p"}`, 422, nil)

	// A crash is a failed case. Anything that says the setup is wrong saves nothing.
	status = 500
	do(t, h, "POST", at+"/versions", `{"text":"v2"}`, 200, nil)
	do(t, h, "GET", at, "", 200, &b)
	if run := b.Versions[1].Results["a"]; run.Passed() || run.Status != "error" {
		t.Fatalf("a crash should fail: %+v", run)
	}
	for _, code := range []int{302, 401, 404} {
		status = code
		do(t, h, "POST", at+"/versions", `{"text":"v3"}`, 502, nil)
	}
	status, answer = 200, `{"message":"hi"}` // it answered, so it is a result
	do(t, h, "POST", at+"/versions", `{"text":"v3"}`, 200, nil)
	external.Close()
	do(t, h, "POST", at+"/versions", `{"text":"v3"}`, 502, nil)
	do(t, h, "GET", at, "", 200, &b)
	if len(b.Versions) != 3 || b.Versions[2].Results["a"].Status != "error" {
		t.Fatalf("got %d versions", len(b.Versions))
	}
	p.AgentURL = "ftp://x"
	do(t, h, "PUT", at, body(t, p), 400, nil)
}

func unmarshal(t *testing.T, data []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatal(err)
	}
}

type person struct {
	t    *testing.T
	base string
	http *http.Client
}

func (p person) do(method, path, body string, want int, out any) {
	p.t.Helper()
	p.send(method, path, body, "", want, out)
}

func (p person) send(method, path, body, auth string, want int, out any) {
	p.t.Helper()
	req, _ := http.NewRequest(method, p.base+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	res, err := p.http.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		p.t.Fatalf("%s %s: got %d %s", method, path, res.StatusCode, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			p.t.Fatal(err)
		}
	}
}

// publicServer signs people in through a pretend GitHub, where the code is the user id.
func publicServer(t *testing.T) (signIn func(id string) person, st *store.Store, db string) {
	t.Helper()
	db = filepath.Join(t.TempDir(), "public.db")
	_, signIn, st = publicServerAt(t, db)
	return signIn, st, db
}

func publicServerWith(t *testing.T) (*Server, func(id string) person, *store.Store) {
	t.Helper()
	return publicServerAt(t, filepath.Join(t.TempDir(), "public.db"))
}

func publicServerAt(t *testing.T, db string) (*Server, func(id string) person, *store.Store) {
	t.Helper()
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user" {
			_, _ = io.WriteString(w, `{"id":`+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")+`,"login":"someone"}`)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"`+r.FormValue("code")+`"}`)
	}))
	t.Cleanup(gh.Close)
	st, err := store.Open(db, strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := NewPublic(st, GitHub{ClientID: "id", ClientSecret: "s", Web: gh.URL, API: gh.URL}, fstest.MapFS{"index.html": {Data: []byte("app")}}, project.English)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return s, func(id string) person {
		jar, _ := cookiejar.New(nil)
		p := person{t, srv.URL, &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
		if id == "" {
			return p
		}
		res, err := p.http.Get(srv.URL + "/auth/login")
		if err != nil {
			t.Fatal(err)
		}
		to, _ := res.Location()
		res, err = p.http.Get(srv.URL + "/auth/callback?code=" + id + "&state=" + to.Query().Get("state"))
		if err != nil {
			t.Fatal(err)
		}
		if to := res.Header.Get("Location"); to != "/" {
			t.Fatalf("sign in went to %s", to)
		}
		return p
	}, st
}

func TestTwoPeopleSeeOnlyTheirOwn(t *testing.T) {
	signIn, st, db := publicServer(t)
	ana, ben, nobody := signIn("1"), signIn("2"), signIn("")

	type key struct{ Key string }
	var anaKey, benKey key
	ana.do("POST", "/api/account/trace-key", `{}`, 200, &anaKey)
	ben.do("POST", "/api/account/trace-key", `{}`, 200, &benKey)
	ana.send("POST", "/v1/traces", failedTrace, "Bearer "+anaKey.Key, 200, nil)
	received := func(p person) (out []trace.Trace) {
		t.Helper()
		var all []trace.Trace
		p.do("GET", "/api/traces", "", 200, &all)
		for _, tr := range all {
			if tr.Source == trace.SourceOTLP {
				out = append(out, tr)
			}
		}
		return out
	}
	if len(received(ana)) != 1 || len(received(ben)) != 0 {
		t.Fatal("a trace should reach only the account whose key sent it")
	}
	// The same trace id from both must not mix.
	ben.send("POST", "/v1/traces", failedTrace, "Bearer "+benKey.Key, 200, nil)
	if a, b := received(ana), received(ben); len(a) != 1 || len(b) != 1 || a[0].ID == b[0].ID {
		t.Fatalf("got %d and %d traces", len(a), len(b))
	}
	for _, auth := range []string{"", "Bearer ", "Bearer wrong", anaKey.Key} {
		nobody.send("POST", "/v1/traces", failedTrace, auth, 401, nil)
	}

	var projects []summary
	ana.do("GET", "/api/projects", "", 200, &projects)
	at := "/api/projects/" + projects[0].ID
	var b fullBench
	ana.do("GET", at, "", 200, &b)
	if len(projects) != 2 || len(b.Versions) != 2 {
		t.Fatalf("a new account should start with the examples: %+v", projects)
	}
	run := "/api/traces/" + b.Versions[0].Results["late"].ID
	mine := "/api/traces/" + received(ana)[0].ID
	ana.do("PUT", at+"/agent-key", `{"key":"ana-agent-secret"}`, 200, nil)
	if err := st.As("gh:1").SetModel(t.Context(), "claude-opus-5-6", "sk-ana-secret"); err != nil {
		t.Fatal(err)
	}

	newCase := `{"projectId":"` + projects[0].ID + `","case":{"title":"x","message":"x","checks":[{"kind":"replies"}]}}`
	requests := []struct{ method, path, body string }{
		{"GET", at, ""}, {"PUT", at, body(t, b.Project)}, {"DELETE", at, `{}`}, {"PUT", at + "/agent-key", `{"key":"x"}`},
		{"POST", at + "/versions", `{"text":"p"}`}, {"POST", at + "/reset", `{}`},
		{"GET", run, ""}, {"POST", run + "/fork", `{"spanId":"x","prompt":"p"}`}, {"GET", mine, ""}, {"GET", mine + "/case", ""}, {"POST", mine + "/case", newCase},
	}
	for _, q := range requests {
		ben.do(q.method, q.path, q.body, 404, nil)
		nobody.do(q.method, q.path, q.body, 401, nil)
	}
	ben.do("POST", "/api/traces/"+received(ben)[0].ID+"/case", newCase, 404, nil) // his trace, her project
	// Pointing a case at her trace shows nothing.
	var his []summary
	ben.do("GET", "/api/projects", "", 200, &his)
	var stolen fullBench
	ben.do("GET", "/api/projects/"+his[0].ID, "", 200, &stolen)
	stolen.Project.Cases[0].TraceID = received(ana)[0].ID
	ben.do("PUT", "/api/projects/"+his[0].ID, body(t, stolen.Project), 200, nil)
	ben.do("GET", "/api/projects/"+his[0].ID, "", 200, &stolen)
	if len(stolen.Origins) != 0 {
		t.Fatal("a case showed another account's trace")
	}

	// Secrets never come back, not even to their owner, and are not readable on disk.
	var config, bench json.RawMessage
	ana.do("GET", "/api/config", "", 200, &config)
	ana.do("GET", at, "", 200, &bench)
	files, _ := filepath.Glob(db + "*")
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		config = append(config, data...)
	}
	for _, secret := range []string{"sk-ana-secret", "ana-agent-secret", anaKey.Key} {
		if bytes.Contains(config, []byte(secret)) || bytes.Contains(bench, []byte(secret)) {
			t.Errorf("%s leaked", secret)
		}
	}
	if k, _ := st.As("gh:1").ModelKey(t.Context()); k != "sk-ana-secret" {
		t.Errorf("got %q", k)
	}
	if k, _ := st.As("gh:2").ModelKey(t.Context()); k != "" {
		t.Error("ben got ana's key")
	}
	ben.do("GET", "/api/config", "", 200, &config)
	if !bytes.Contains(config, []byte(`"simulated":true`)) {
		t.Error("ben should still have the simulated model")
	}

	// Leaving removes one account and not the other.
	ana.do("DELETE", "/api/account", `{}`, 200, nil)
	ana.do("GET", "/api/projects", "", 401, nil)
	nobody.send("POST", "/v1/traces", failedTrace, "Bearer "+anaKey.Key, 401, nil)
	ben.do("GET", "/api/projects/"+his[0].ID, "", 200, nil)
	ben.do("POST", "/api/logout", `{}`, 200, nil)
	ben.do("GET", "/api/projects", "", 401, nil)
}

func TestSignInNeedsItsState(t *testing.T) {
	signIn, _, _ := publicServer(t)
	p := signIn("")
	res, err := p.http.Get(p.base + "/auth/callback?code=1&state=guess")
	if err != nil {
		t.Fatal(err)
	}
	if res.Header.Get("Location") != "/?signin=failed" {
		t.Fatalf("got %s", res.Header.Get("Location"))
	}
	p.do("GET", "/api/projects", "", 401, nil)
}

func TestSignInGoesBackToThePage(t *testing.T) {
	signIn, _, _ := publicServer(t)
	for next, want := range map[string]string{
		"/join/abc":               "/join/abc",
		"/traces?q=a+b&status=ok": "/traces?q=a+b&status=ok",
		"/join/abc?signin=failed": "/join/abc",
		"":                        "/",
		"//evil.example":          "/",
		"/\\evil.example":         "/",
		"/%5Cevil.example":        "/",
		"/%2Fevil.example":        "/",
		"https://evil.example/":   "/",
		"javascript:alert(1)":     "/",
		"/auth/login":             "/",
		"/x\r\nSet-Cookie: a=b":   "/",
	} {
		for _, ok := range []bool{true, false} {
			p := signIn("")
			res, err := p.http.Get(p.base + "/auth/login?next=" + url.QueryEscape(next))
			if err != nil {
				t.Fatal(err)
			}
			to, _ := res.Location()
			state, want := to.Query().Get("state"), want
			if !ok {
				state = "guess"
				if strings.Contains(want, "?") {
					want += "&signin=failed"
				} else {
					want += "?signin=failed"
				}
			}
			if res, err = p.http.Get(p.base + "/auth/callback?code=1&state=" + state); err != nil {
				t.Fatal(err)
			}
			if got := res.Header.Get("Location"); got != want {
				t.Errorf("next %q, ok %v: went to %q, want %q", next, ok, got, want)
			}
		}
	}
}

func TestPublicServerStaysOutOfPrivateNetworks(t *testing.T) {
	signIn, _, _ := publicServer(t)
	p := signIn("1")
	var list []summary
	p.do("GET", "/api/projects", "", 200, &list)
	at := "/api/projects/" + list[0].ID
	var b benchBody
	p.do("GET", at, "", 200, &b)
	b.Project.AgentURL, b.Project.Revision = "http://example.com", 0
	p.do("PUT", at, body(t, b.Project), 400, nil)
	for _, host := range []string{"127.0.0.1", "localhost", "[::1]", "169.254.169.254", "10.0.0.1", "100.64.0.1", "[::ffff:127.0.0.1]", "[fd12::1]", "[64:ff9b::a9fe:a9fe]"} {
		b.Project.AgentURL = "https://" + host + ":9"
		p.do("PUT", at, body(t, b.Project), 200, nil)
		var e struct{ Error string }
		p.do("POST", at+"/versions", `{"text":"p"}`, 502, &e)
		if !strings.Contains(e.Error, "public address") {
			t.Errorf("%s: %s", host, e.Error)
		}
	}
}

func TestHourlyLimit(t *testing.T) {
	var l limiter
	if !l.allow("a", 3, 3) || l.allow("a", 1, 3) || !l.allow("b", 1, 3) {
		t.Error("each account has its own limit")
	}
}

func TestProjectListShowsTheLatestState(t *testing.T) {
	h := newServer(t)
	var list []summary
	do(t, h, "GET", "/api/projects", "", 200, &list)
	if s := list[0]; s.Current != 8 || s.Passing != 4 || s.LastRun == 0 {
		t.Fatalf("got %+v", s)
	}
	var b benchBody
	do(t, h, "GET", refunds, "", 200, &b)
	b.Project.Cases[1].Message = "changed" // it failed or passed before, and no longer counts
	do(t, h, "PUT", refunds, body(t, b.Project), 200, nil)
	do(t, h, "GET", "/api/projects", "", 200, &list)
	if list[0].Current != 7 {
		t.Fatalf("got %+v", list[0])
	}
	do(t, h, "POST", "/v1/traces", failedTrace, 200, nil)
	var received []trace.Trace
	do(t, h, "GET", "/api/traces?source=otlp", "", 200, &received)
	if len(received) != 1 || received[0].ID != "ab02" {
		t.Fatalf("got %d", len(received))
	}
	var p project.Project
	do(t, h, "POST", "/api/projects", `{"name":"Mine","agentUrl":"http://localhost:1"}`, 200, &p)
	if p.AgentURL != "http://localhost:1" {
		t.Fatalf("got %+v", p)
	}
}
