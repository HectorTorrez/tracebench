package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

func newServer(t *testing.T) http.Handler {
	t.Helper()
	return newServerWith(t, agent.SimModel{})
}

func newServerWith(t *testing.T, m agent.Model) http.Handler {
	t.Helper()
	return newServerAt(t, filepath.Join(t.TempDir(), "test.db"), m)
}

func newServerAt(t *testing.T, path string, m agent.Model) http.Handler {
	t.Helper()
	st, err := store.Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s, err := New(context.Background(), st, m, fstest.MapFS{"index.html": {Data: []byte("app")}}, project.English)
	if err != nil {
		t.Fatal(err)
	}
	s.AllowedHosts = []string{"example.com"} // what httptest.NewRequest sends
	return s.Handler()
}

func do(t *testing.T, h http.Handler, method, path, body string, wantCode int, out any) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != wantCode {
		t.Fatalf("%s %s: got %d %s", method, path, w.Code, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
}

// brokenModel fails or stalls like a hosted model can.
type brokenModel struct {
	agent.SimModel
	real  bool
	fail  bool
	delay time.Duration
}

func (m *brokenModel) Simulated() bool { return !m.real }

func (m *brokenModel) Next(ctx context.Context, s project.Setup, msgs []agent.Message) (agent.Turn, error) {
	if m.fail {
		return agent.Turn{}, agent.ModelError{Msg: "out of credits"}
	}
	select {
	case <-time.After(m.delay):
	case <-ctx.Done():
		return agent.Turn{}, ctx.Err()
	}
	return m.SimModel.Next(ctx, s, msgs)
}

func TestModelFailureKeepsTheBench(t *testing.T) {
	m := &brokenModel{}
	h := newServerWith(t, m)
	m.fail = true
	var e struct{ Error string }
	do(t, h, "POST", refunds+"/reset", `{}`, 502, &e)
	do(t, h, "POST", refunds+"/versions", `{"text":"p"}`, 502, nil)
	var b benchBody
	do(t, h, "GET", refunds, "", 200, &b)
	if e.Error != "out of credits" || len(b.Versions) != 2 {
		t.Fatalf("got %q and %d versions", e.Error, len(b.Versions))
	}
}

func TestSlowModelOutlivesReadTimeout(t *testing.T) {
	m := &brokenModel{}
	srv := httptest.NewUnstartedServer(newServerWith(t, m))
	m.delay = 150 * time.Millisecond
	srv.Config.ReadTimeout = 100 * time.Millisecond
	srv.Start()
	defer srv.Close()
	res, err := http.Post(srv.URL+refunds+"/versions", "application/json", strings.NewReader(`{"text":"p"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("got %d", res.StatusCode)
	}
}

type benchBody struct {
	Project  project.Project
	Versions []version
	Keys     map[string]string
}

const refunds = "/api/projects/refunds"

// The examples come with simulated runs, and people choose a real model after that.
func TestForkContinuesWithTheModelOfTheRun(t *testing.T) {
	s, signIn, st := publicServerWith(t)
	ana := signIn("1")
	const opus, sonnet = "claude-code/opus", "claude-code/sonnet"
	var projects []summary
	ana.do("GET", "/api/projects", "", 200, &projects)
	var b benchBody
	ana.do("GET", "/api/projects/"+projects[0].ID, "", 200, &b)
	var parent, forked trace.Trace
	for _, run := range b.Versions[0].Results {
		ana.do("GET", "/api/traces/"+run.ID, "", 200, &parent)
		break
	}
	const me = "gh:1"
	if err := st.As(me).SetModel(t.Context(), opus, ""); err != nil {
		t.Fatal(err)
	}
	var turn string
	for _, sp := range parent.Spans {
		if sp.Kind == trace.KindLLM {
			turn = sp.ID
			break
		}
	}
	ana.do("POST", "/api/traces/"+parent.ID+"/fork", `{"spanId":"`+turn+`","prompt":"Only refund within 30 days."}`, 200, &forked)
	if want := (agent.SimModel{}).Name(); forked.Model != want {
		t.Fatalf("the fork used %q, want %q", forked.Model, want)
	}

	r := withUser(httptest.NewRequest("POST", "/", nil), store.User{ID: me, Model: opus})
	name := func(source, model string) string {
		t.Helper()
		m, err := s.forkModel(r, &trace.Trace{Source: source, Model: model})
		if err != nil {
			t.Fatal(err)
		}
		return m.Name()
	}
	if got := name(trace.SourceDemo, sonnet); got != opus {
		t.Errorf("without a computer that has it: got %q, want the chosen model", got)
	}
	s.computers.alive(me, "pc", "pc", []string{opus, sonnet})
	defer s.Disconnect()
	if got := name(trace.SourceDemo, sonnet); got != sonnet {
		t.Errorf("another model of the plan: got %q", got)
	}
	if got := name(trace.SourceOTLP, sonnet); got != opus {
		t.Errorf("a received trace: got %q, want the chosen model", got)
	}
}

func TestVersionForkAndReset(t *testing.T) {
	h := newServer(t)
	do(t, h, "POST", refunds+"/versions", `{"text":"Only refund orders delivered in the last 30 days."}`, 200, nil)
	var b benchBody
	do(t, h, "GET", refunds, "", 200, &b)
	if len(b.Versions) != 3 || len(b.Versions[2].Results) != len(b.Project.Cases) || b.Project.Prompt != b.Versions[2].Text {
		t.Fatalf("want 3 complete versions, got %d", len(b.Versions))
	}

	var parent, forked trace.Trace
	do(t, h, "GET", "/api/traces/"+b.Versions[0].Results["late"].ID, "", 200, &parent)
	turn := parent.Checks[0].SpanID
	do(t, h, "POST", "/api/traces/"+parent.ID+"/fork", `{"spanId":"`+turn+`","prompt":"Only refund within 30 days."}`, 200, &forked)
	if !forked.Passed() || forked.ForkedFrom != parent.ID || forked.ProjectID != "refunds" {
		t.Fatalf("fork should pass: %+v", forked.Checks)
	}
	do(t, h, "POST", "/api/traces/"+parent.ID+"/fork", `{"spanId":"x","prompt":"p"}`, 422, nil)

	do(t, h, "POST", refunds+"/reset", `{}`, 200, nil)
	b = benchBody{}
	do(t, h, "GET", refunds, "", 200, &b)
	if len(b.Versions) != 2 || b.Versions[0].N != 1 {
		t.Fatalf("reset should restore v1 and v2, got %+v", b.Versions)
	}
	do(t, h, "GET", "/api/traces/"+forked.ID, "", 404, nil)
	do(t, h, "GET", "/api/projects/appointments", "", 200, &b)
	if len(b.Versions) != 2 {
		t.Fatal("reset should leave other projects alone")
	}
}

func body(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEditingAProject(t *testing.T) {
	h := newServer(t)
	var b benchBody
	do(t, h, "GET", refunds, "", 200, &b)
	old := b.Versions[1].Results["status"]
	if b.Keys["status"] != old.SetupKey {
		t.Fatal("a fresh result should match its case")
	}

	// Editing one case outdates only that case, and old runs keep their own setup.
	p := b.Project
	p.Example, p.ID, p.Revision = "", "other", 0
	for i := range p.Cases {
		if p.Cases[i].ID == "status" {
			p.Cases[i].Message = "From: noor@example.com\n\nRefund order #1042"
		}
	}
	do(t, h, "PUT", refunds, body(t, p), 200, nil)
	do(t, h, "GET", refunds, "", 200, &b)
	if b.Project.ID != "refunds" || b.Project.Example != "refunds" {
		t.Errorf("the id and example can't be edited: %+v", b.Project)
	}
	if b.Keys["status"] == old.SetupKey || b.Keys["late"] != b.Versions[1].Results["late"].SetupKey {
		t.Error("only the edited case should be outdated")
	}
	var tr trace.Trace
	do(t, h, "GET", "/api/traces/"+old.ID, "", 200, &tr)
	if !strings.Contains(tr.Setup.Case.Message, "#1101") {
		t.Error("an old run should keep the case it ran")
	}

	for name, edit := range map[string]func(*project.Project){
		"no name":        func(p *project.Project) { p.Name = " " },
		"tool name":      func(p *project.Project) { p.Tools[0].Name = "look up" },
		"missing tool":   func(p *project.Project) { p.Tools = p.Tools[1:]; p.Cases[0].Checks[0].Tool = "lookup_order" },
		"missing param":  func(p *project.Project) { p.Tools[0].Params = nil },
		"no checks":      func(p *project.Project) { p.Cases[0].Checks = nil },
		"repeated case":  func(p *project.Project) { p.Cases[1].ID = p.Cases[0].ID },
		"empty contains": func(p *project.Project) { p.Cases[0].Checks[0] = project.Check{Kind: project.ReplyContains} },
	} {
		var bad project.Project
		if err := json.Unmarshal([]byte(body(t, p)), &bad); err != nil {
			t.Fatal(err)
		}
		edit(&bad)
		var e struct{ Error string }
		do(t, h, "PUT", refunds, body(t, bad), 400, &e)
		if e.Error == "" {
			t.Errorf("%s: no explanation", name)
		}
	}
}

func TestOwnProject(t *testing.T) {
	m := &brokenModel{}
	h := newServerWith(t, m)
	var p project.Project
	do(t, h, "POST", "/api/projects", `{"name":"Mine"}`, 200, &p)
	at := "/api/projects/" + p.ID
	do(t, h, "POST", at+"/versions", `{"text":"p"}`, 422, nil) // no cases
	do(t, h, "POST", at+"/reset", `{}`, 422, nil)
	p.Cases = []project.Case{{ID: "a", Title: "A", Message: "hi", Checks: []project.Check{{Kind: project.Replies}}}}
	do(t, h, "PUT", at, body(t, p), 200, nil)
	do(t, h, "POST", at+"/versions", `{"text":"p"}`, 422, nil) // the simulated model can't run it
	do(t, h, "DELETE", at, `{}`, 200, nil)
	do(t, h, "GET", at, "", 404, nil)
	do(t, h, "DELETE", at, `{}`, 404, nil)

	do(t, h, "POST", "/api/projects", `{"example":"appointments"}`, 200, &p)
	var b benchBody
	do(t, h, "GET", "/api/projects/"+p.ID, "", 200, &b)
	if p.ID == "appointments" || len(b.Versions) != 2 {
		t.Errorf("an example can be copied with its versions, got %d", len(b.Versions))
	}
}

func TestRealModelSpendsNothingUnasked(t *testing.T) {
	m := &brokenModel{real: true, fail: true}
	h := newServerWith(t, m)
	do(t, h, "POST", refunds+"/reset", `{}`, 200, nil)
	var b benchBody
	do(t, h, "GET", refunds, "", 200, &b)
	if len(b.Versions) != 0 || len(b.Project.Cases) != 8 {
		t.Errorf("got %d versions", len(b.Versions))
	}
}

func TestUpgradeFromBeforeProjects(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE prompts (id INTEGER PRIMARY KEY AUTOINCREMENT, n INTEGER NOT NULL UNIQUE, text TEXT NOT NULL, created_at INTEGER NOT NULL);
		CREATE TABLE traces (id TEXT PRIMARY KEY, source TEXT NOT NULL, prompt_id INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, data TEXT NOT NULL);
		CREATE TABLE spans (trace_id TEXT NOT NULL REFERENCES traces(id) ON DELETE CASCADE, id TEXT NOT NULL, data TEXT NOT NULL, PRIMARY KEY (trace_id, id)) WITHOUT ROWID;
		INSERT INTO prompts VALUES (7, 1, 'my prompt', 1);
		INSERT INTO traces VALUES ('t1', 'demo', 7, 1, '{"id":"t1","source":"demo","caseId":"late","promptId":7,"checks":[]}'), ('o1', 'otlp', 0, 1, '{"id":"o1","source":"otlp","checks":[]}');
		INSERT INTO spans VALUES ('t1', 's1', '{"id":"s1","kind":"llm","input":"[{\"role\":\"system\",\"content\":\"my prompt\"}]","output":"{}"}');`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for range 2 { // opening twice must not upgrade twice
		h := newServerAt(t, path, agent.SimModel{})
		var b benchBody
		do(t, h, "GET", refunds, "", 200, &b)
		if len(b.Versions) != 1 || b.Project.Prompt != "my prompt" || b.Versions[0].Results["late"].SetupKey != b.Keys["late"] {
			t.Fatalf("old runs should belong to the refund store: %+v", b.Versions)
		}
		var list []trace.Trace
		do(t, h, "GET", "/api/traces", "", 200, &list)
		if len(list) < 2 {
			t.Fatal("traces were lost")
		}
		do(t, h, "GET", "/api/projects/appointments", "", 200, nil)
		do(t, h, "POST", "/api/traces/t1/fork", `{"spanId":"s1","prompt":"Only refund within 30 days."}`, 200, nil)
	}
}

func TestOTLPBatchesMerge(t *testing.T) {
	h := newServer(t)
	export := func(span string) string { return `{"resourceSpans":[{"scopeSpans":[{"spans":[` + span + `]}]}]}` }
	// The child arrives first, as exporters do.
	do(t, h, "POST", "/v1/traces", export(`{"traceId":"AB01","spanId":"02","parentSpanId":"01","name":"chat","startTimeUnixNano":"1700000000100000000","endTimeUnixNano":"1700000000400000000",
		"attributes":[{"key":"gen_ai.operation.name","value":{"stringValue":"chat"}},{"key":"gen_ai.usage.input_tokens","value":{"intValue":"120"}}]}`), 200, nil)
	do(t, h, "POST", "/v1/traces", export(`{"traceId":"ab01","spanId":"01","name":"my-agent","startTimeUnixNano":1700000000000000000,"endTimeUnixNano":1700000000500000000,"status":{"code":2}}`), 200, nil)

	var tr trace.Trace
	do(t, h, "GET", "/api/traces/ab01", "", 200, &tr)
	if tr.Name != "my-agent" || len(tr.Spans) != 2 || tr.TokensIn != 120 || tr.Status != "error" || tr.DurationMs != 500 {
		t.Fatalf("got %+v", tr)
	}
	if tr.Spans[1].StartMs != 100 || tr.Spans[1].Kind != trace.KindLLM {
		t.Fatalf("got %+v", tr.Spans[1])
	}
	do(t, h, "POST", "/v1/traces", export(`{"name":"no ids"}`), 400, nil)
	do(t, h, "POST", "/v1/traces", "nope", 400, nil)
}

func TestStaticFallback(t *testing.T) {
	h := newServer(t)
	do(t, h, "GET", "/traces/abc", "", 200, nil)
	do(t, h, "GET", "/assets/gone.js", "", 404, nil)
	do(t, h, "GET", "/api/nope", "", 404, nil)
}

func TestLanguage(t *testing.T) {
	h := newServer(t)
	as := func(lang, method, path, body string, out any) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "lang", Value: lang})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if err := json.Unmarshal(w.Body.Bytes(), out); w.Code != 200 || err != nil {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
	}
	var ok any
	var b benchBody
	as("es", "POST", refunds+"/reset", `{}`, &ok)
	do(t, h, "GET", refunds, "", 200, &b)
	if b.Project.Name != "Tienda de reembolsos" || len(b.Versions) != 2 {
		t.Fatalf("got %q", b.Project.Name)
	}
	var rules []agent.RuleInfo
	as("es", "POST", "/api/rules", `{"example":"refunds","text":"Reembolsa solo pedidos de los últimos 10 días"}`, &rules)
	if rules[0].Label != "Plazo de reembolso: 10 días" {
		t.Fatalf("got %+v", rules[0])
	}
	var p project.Project
	as("xx", "POST", "/api/projects", `{"name":"Mine"}`, &p)
	if p.Prompt != "You are a helpful assistant." {
		t.Fatalf("an unknown language should use the server's: %q", p.Prompt)
	}
}

type stubRealModel struct{ reply string }

func (m *stubRealModel) Name() string    { return "stub-real" }
func (m *stubRealModel) Simulated() bool { return false }
func (m *stubRealModel) Next(_ context.Context, _ project.Setup, msgs []agent.Message) (agent.Turn, error) {
	return agent.Turn{Decision: agent.Decision{Reply: m.reply}, Model: m.Name(), TokensIn: 12, TokensOut: 5}, nil
}

func TestForkReceivedOTLPAPI(t *testing.T) {
	h := newServerWith(t, &stubRealModel{reply: "No rain expected."})
	seen := map[string]bool{}
	ingestFile := func(name, ct string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "otlp", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/v1/traces", bytes.NewReader(data))
		r.Header.Set("Content-Type", ct)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("ingest %s: got %d %s", name, w.Code, w.Body)
		}
		var list []trace.Trace
		do(t, h, "GET", "/api/traces?source=otlp", "", 200, &list)
		for _, tr := range list {
			if !seen[tr.ID] {
				seen[tr.ID] = true
				return tr.ID
			}
		}
		t.Fatalf("ingest %s: no new trace stored", name)
		return ""
	}

	// JSON OTLP trace: mid-conversation fork and reload from SQLite.
	jsonID := ingestFile("js-openinference-openai-json-rooted.json", "application/json")
	var parent trace.Trace
	do(t, h, "GET", "/api/traces/"+jsonID, "", 200, &parent)
	var llmIDs []string
	for _, s := range parent.Spans {
		if s.Kind == trace.KindLLM {
			llmIDs = append(llmIDs, s.ID)
		}
	}
	if len(llmIDs) < 2 {
		t.Fatalf("expected at least 2 LLM spans, got %d", len(llmIDs))
	}
	var forked trace.Trace
	do(t, h, "POST", "/api/traces/"+jsonID+"/fork", `{"spanId":"`+llmIDs[1]+`","prompt":"Be super concise."}`, 200, &forked)
	if forked.ForkedFrom != jsonID || forked.ForkSpan != llmIDs[1] || forked.ProjectID != "" || forked.Source != trace.SourceDemo {
		t.Fatalf("unexpected forked trace: %+v", forked)
	}
	// Reloading from SQLite preserves Setup.Tools and inherited spans.
	var loaded trace.Trace
	do(t, h, "GET", "/api/traces/"+forked.ID, "", 200, &loaded)
	if loaded.Setup == nil || len(loaded.Setup.Tools) != 1 || loaded.Setup.Tools[0].Name != "get_forecast" {
		t.Fatalf("reloaded fork lost tools: %+v", loaded.Setup)
	}
	var runs []trace.Trace
	do(t, h, "GET", "/api/traces?source=demo", "", 200, &runs)
	found := false
	for _, r := range runs {
		if r.ID == forked.ID {
			found = true
		}
	}
	if !found {
		t.Error("forked OTLP trace should appear in demo runs list")
	}

	// Protobuf OTLP trace: fork from start (empty spanId).
	pbID := ingestFile("js-vercel-ai7-protobuf.pb", "application/x-protobuf")
	var pbFork trace.Trace
	do(t, h, "POST", "/api/traces/"+pbID+"/fork", `{"prompt":"Be brief."}`, 200, &pbFork)
	if pbFork.ForkedFrom != pbID || pbFork.Spans[0].Output != "No rain expected." {
		t.Fatalf("unexpected protobuf fork: %+v", pbFork)
	}

	// No-content OTLP trace returns 422.
	noContentID := ingestFile("js-otel-openai-json-nocontent-bare.json", "application/json")
	do(t, h, "POST", "/api/traces/"+noContentID+"/fork", `{"prompt":"Be brief."}`, 422, nil)

	// Unknown spanId returns 422.
	do(t, h, "POST", "/api/traces/"+jsonID+"/fork", `{"spanId":"missing","prompt":"Be brief."}`, 422, nil)

	// Simulated model returns 422 on received OTLP trace.
	simH := newServer(t)
	data, _ := os.ReadFile(filepath.Join("..", "otlp", "testdata", "js-openinference-openai-json-rooted.json"))
	r := httptest.NewRequest("POST", "/v1/traces", bytes.NewReader(data))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	simH.ServeHTTP(w, r)
	var simList []trace.Trace
	do(t, simH, "GET", "/api/traces?source=otlp", "", 200, &simList)
	do(t, simH, "POST", "/api/traces/"+simList[0].ID+"/fork", `{"prompt":"Be brief."}`, 422, nil)
}
