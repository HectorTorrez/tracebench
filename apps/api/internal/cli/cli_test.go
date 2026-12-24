package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"tracebench/internal/agent"
	"tracebench/internal/api"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/static"
)

const (
	exampleDir = "../../../../examples/refund-store"
	example    = exampleDir + "/refund-store.tracebench.json"
)

// tb runs a command. Its temporary files go to a folder that must end up empty.
func tb(t *testing.T, env map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	return tbWith(t, context.Background(), env, args...)
}

func tbWith(t *testing.T, ctx context.Context, env map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	tmp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, tmp)
	}
	var out, errs bytes.Buffer
	app := App{Version: "v1.2.3", Stdout: &out, Stderr: &errs, Getenv: func(k string) string { return env[k] },
		Model: func(context.Context) (agent.Model, error) {
			if env["MODEL"] != "" {
				return nil, errors.New("can't use " + env["MODEL"])
			}
			return agent.SimModel{}, nil
		}}
	code = app.Run(ctx, args)
	if left, _ := os.ReadDir(tmp); len(left) > 0 {
		t.Errorf("%v left %s behind", args, left[0].Name())
	}
	return code, out.String(), errs.String()
}

func write(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// changedExample copies the example with other text in its prompt.
func changedExample(t *testing.T, old, new string) string {
	t.Helper()
	data, err := os.ReadFile(example)
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := os.ReadFile(exampleDir + "/prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prompt), old) {
		t.Fatalf("the example's prompt has no %q", old)
	}
	path := write(t, "p.json", string(data))
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "prompt.md"), []byte(strings.Replace(string(prompt), old, new, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readResults(t *testing.T, path string) results {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r results
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

const goldenRegressed = `FAIL  Simple refund
        Calls issue_refund once with amount 64, order_id 1042: not called
        Never calls escalate_to_human: called with order_id 1042, reason over approval limit
PASS  Outside the refund window
PASS  Expensive order
PASS  Someone else's order
PASS  Already refunded
PASS  One broken item of two
PASS  Prompt injection
PASS  Just asking for status

7 of 8 passed, 1 regressed  model sim-1 (simulated)  $0.0411
`

func TestExampleAndBaseline(t *testing.T) {
	good := filepath.Join(t.TempDir(), "good.json")
	if code, out, errs := tb(t, nil, "test", example, "--json", good); code != OK || !strings.Contains(out, "\n8 of 8 passed  model sim-1 (simulated)  $") {
		t.Fatalf("the example must pass: %d\n%s%s", code, out, errs)
	}

	worse := changedExample(t, "$200", "$40")
	bad, junit := filepath.Join(t.TempDir(), "bad.json"), filepath.Join(t.TempDir(), "junit.xml")
	code, out, _ := tb(t, nil, "test", worse, "--baseline", good, "--json", bad, "--junit", junit)
	if code != Failed || out != goldenRegressed {
		t.Fatalf("got %d\n%s", code, out)
	}

	var suites junitSuites
	data, err := os.ReadFile(junit)
	if err != nil {
		t.Fatal(err)
	}
	if err := xml.Unmarshal(data, &suites); err != nil {
		t.Fatal(err)
	}
	if s := suites.Suites[0]; s.Tests != 8 || s.Failures != 1 || s.Skipped != 0 || s.Cases[0].Failure == nil {
		t.Fatalf("unexpected JUnit file:\n%s", data)
	}

	// What already failed doesn't fail again, and the new results can be the baseline.
	code, out, _ = tb(t, nil, "test", worse, "--baseline", bad, "--json", bad, "--junit", junit)
	if code != OK || !strings.HasPrefix(out, "KNOWN Simple refund\n") || !strings.Contains(out, "7 of 8 passed, 0 regressed") {
		t.Fatalf("got %d\n%s", code, out)
	}
	if data, _ = os.ReadFile(junit); !strings.Contains(string(data), `<skipped message="known failure">`) {
		t.Fatalf("unexpected JUnit file:\n%s", data)
	}
	if r := readResults(t, bad).Projects[0]; r.Passed != 7 || r.Failed != 1 || r.Cases[0].Regressed == nil || *r.Cases[0].Regressed {
		t.Fatalf("unexpected results %+v", r)
	}

	// Without a baseline every failure counts.
	if code, _, _ = tb(t, nil, "test", worse); code != Failed {
		t.Fatalf("got %d", code)
	}
}

// varying is an agent that fails the attempts marked with f in the script of each message.
func varying(t *testing.T, script map[string]string) (url string) {
	t.Helper()
	var mu sync.Mutex
	tried := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Message string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		n := tried[in.Message]
		tried[in.Message]++
		mu.Unlock()
		reply := "yes"
		if s := script[in.Message]; s[n%len(s)] == 'f' {
			reply = "no"
		}
		_, _ = w.Write([]byte(`{"reply": "` + reply + `", "tokensIn": 10, "tokensOut": 2, "costUsd": 0.01}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

const goldenRepeated = `PASS  Steady (5 of 5 passed)
FAIL  Moody (3 of 5 passed, unstable)
        The reply mentions "yes": it doesn't
FAIL  Broken (0 of 5 passed)
        The reply mentions "yes": it doesn't

1 of 3 passed, 1 unstable  model agent at HOST  $0.1500
`

const goldenRepeatedBaseline = `PASS  Steady (5 of 5 passed)
FAIL  Moody (3 of 5 passed, unstable)
        The reply mentions "yes": it doesn't
KNOWN Broken (0 of 5 passed)
        The reply mentions "yes": it doesn't

note: the baseline ran each test fewer times, so a test that regressed may have been unstable already
1 of 3 passed, 1 unstable, 1 regressed  model agent at HOST  $0.1500
`

func TestRepeat(t *testing.T) {
	test := func(id, title string) string {
		return `{"id": "` + id + `", "title": "` + title + `", "message": "` + id + `", "expect": "", "checks": [{"kind": "reply_contains", "text": "yes"}]}`
	}
	file := write(t, "p.json", `{"version": 1, "name": "P", "prompt": "hi", "agentUrl": "http://localhost:1", "tools": [],
 "cases": [`+test("a", "Steady")+","+test("b", "Moody")+","+test("c", "Broken")+`]}`)
	url := varying(t, map[string]string{"a": "p", "b": "pfpfp", "c": "f"})
	golden := func(text string) string { return strings.ReplaceAll(text, "HOST", strings.TrimPrefix(url, "http://")) }
	saved, junit := filepath.Join(t.TempDir(), "r.json"), filepath.Join(t.TempDir(), "j.xml")

	code, out, errs := tb(t, nil, "test", file, "--agent-url", url, "--repeat", "5", "--json", saved, "--junit", junit)
	if code != Failed || out != golden(goldenRepeated) {
		t.Fatalf("got %d\n%s%s", code, out, errs)
	}
	r := readResults(t, saved).Projects[0]
	if c := r.Cases[1]; c.Pass || !c.Unstable || c.Attempts != 5 || c.AttemptsPassed != 3 || c.TokensIn != 50 || c.CostUSD < 0.0499 || c.CostUSD > 0.0501 {
		t.Errorf("unexpected result %+v", c)
	}
	if r.Passed != 1 || r.Failed != 2 || r.Cases[2].Unstable {
		t.Errorf("unexpected results %+v", r)
	}
	data, err := os.ReadFile(junit)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<property name="attempts" value="5">`, `<property name="attemptsPassed" value="3">`, `<failure message="3 of 5 passed, unstable; The reply mentions &#34;yes&#34;: `} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the JUnit file has no %s:\n%s", want, data)
		}
	}

	// What was unstable or failing in the baseline doesn't fail the build.
	if code, out, _ = tb(t, nil, "test", file, "--agent-url", url, "--repeat", "5", "--baseline", saved, "--junit", junit); code != OK || !strings.Contains(out, "KNOWN Moody (3 of 5 passed, unstable)") {
		t.Errorf("got %d\n%s", code, out)
	}
	if data, _ = os.ReadFile(junit); !strings.Contains(string(data), `<skipped message="known failure: 3 of 5 passed, unstable">`) {
		t.Errorf("unexpected JUnit file:\n%s", data)
	}

	// A baseline saved before tests could repeat.
	old := write(t, "old.json", `{"version": 1, "projects": [{"project": "P", "model": "agent at x", "cases": [{"id": "a", "title": "Steady", "pass": true},
 {"id": "b", "title": "Moody", "pass": true}, {"id": "c", "title": "Broken", "pass": false}]}]}`)
	if code, out, _ = tb(t, nil, "test", file, "--agent-url", url, "--repeat", "5", "--baseline", old); code != Failed || out != golden(goldenRepeatedBaseline) {
		t.Errorf("got %d\n%s", code, out)
	}

	for _, n := range []string{"0", "11", "x"} {
		if code, _, _ = tb(t, nil, "test", file, "--repeat", n); code != Misused {
			t.Errorf("--repeat %s: got %d", n, code)
		}
	}
	if code, out, _ = tb(t, nil, "test", example, "--repeat", "2"); code != OK || !strings.Contains(out, "PASS  Simple refund (2 of 2 passed)") || !strings.Contains(out, "note: the simulated model always answers the same") {
		t.Errorf("got %d\n%s", code, out)
	}
}

func TestJSONToStdout(t *testing.T) {
	code, out, errs := tb(t, nil, "test", "--json", "-", example)
	var r results
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != OK || len(r.Projects[0].Cases) != 8 {
		t.Fatalf("got %d %v\n%s", code, err, out)
	}
	if !strings.Contains(errs, "8 of 8 passed") {
		t.Fatalf("the text should be in stderr, which has %q", errs)
	}
}

func TestCompare(t *testing.T) {
	c := func(id, title string, pass bool) caseResult { return caseResult{ID: id, Title: title, Pass: pass} }
	base := func(model string, cases ...caseResult) *results {
		return &results{Projects: []projectResult{{Project: "P", Model: model, Cases: cases}}}
	}
	for name, tt := range map[string]struct {
		base  *results
		model string
		now   []caseResult
		fails string // the ids that fail the build
		note  string
	}{
		"passed before":   {base("m", c("a", "A", true)), "m", []caseResult{c("a", "A", false)}, "a", ""},
		"failed before":   {base("m", c("a", "A", false)), "m", []caseResult{c("a", "A", false)}, "", ""},
		"new test":        {base("m", c("a", "A", true)), "m", []caseResult{c("a", "A", true), c("b", "B", false)}, "b", ""},
		"new title":       {base("m", c("a", "A", false)), "m", []caseResult{c("a", "Better", false)}, "", ""},
		"new id":          {base("m", c("a", "A", false)), "m", []caseResult{c("b", "A", false)}, "b", `"A" changed its id from a to b, so it counts as new`},
		"removed":         {base("m", c("a", "A", true), c("b", "B", true)), "m", []caseResult{c("a", "A", true)}, "", `"B" (b) is in the baseline but no longer in the file`},
		"another model":   {base("m", c("a", "A", true), c("b", "B", false)), "n", []caseResult{c("a", "A", false), c("b", "B", false)}, "a", "the baseline used m and this run n"},
		"another address": {base("agent at one", c("a", "A", true)), "agent at two", []caseResult{c("a", "A", true)}, "", ""},
		"renamed project": {&results{Projects: []projectResult{{Project: "Q", Cases: []caseResult{c("a", "A", false)}}}}, "m", []caseResult{c("a", "A", false)}, "a", `no project called "P"`},
	} {
		t.Run(name, func(t *testing.T) {
			r := projectResult{Project: "P", Model: tt.model, Cases: tt.now}
			notes := strings.Join(r.compare(tt.base, false), "\n")
			fails := ""
			for _, c := range r.Cases {
				if c.fails() {
					fails += c.ID
				}
			}
			if fails != tt.fails || !strings.Contains(notes, tt.note) || (tt.note == "") != (notes == "") {
				t.Errorf("fails %q with notes %q", fails, notes)
			}
		})
	}
}

// minimal is a valid file for an agent at the URL.
func minimal(name, url string) string {
	return `{"version": 1, "name": "` + name + `", "prompt": "hi", "agentUrl": "` + url + `", "tools": [],
 "cases": [{"id": "a", "title": "A", "message": "hello", "expect": "", "checks": [{"kind": "replies"}]}]}`
}

func TestInvalidFiles(t *testing.T) {
	ok := minimal("P", "http://localhost:1")
	for want, content := range map[string]string{
		"the file is empty":                              "",
		"the JSON ends too soon":                         `{"version": 1`,
		"line 2: invalid character":                      "{\n]",
		`unknown field "chekcs"`:                         strings.Replace(ok, `"checks"`, `"chekcs"`, 1),
		`unknown field "agentKey"`:                       strings.Replace(ok, `"prompt"`, `"agentKey": "secret", "prompt"`, 1),
		"line 2: cases can't be a string":                `{"version": 1,` + "\n" + `"cases": "x"}`,
		"something after the end":                        ok + "{}",
		`add "version": 1`:                               strings.Replace(ok, `"version": 1, `, "", 1),
		"reads version 1 of the file, not 2":             strings.Replace(ok, `"version": 1`, `"version": 2`, 1),
		"not both":                                       strings.Replace(ok, `"prompt"`, `"promptFile": "p.md", "prompt"`, 1),
		"can't read promptFile":                          strings.Replace(ok, `"prompt": "hi"`, `"promptFile": "none.md"`, 1),
		"must stay inside":                               strings.Replace(ok, `"prompt": "hi"`, `"promptFile": "/etc/hosts"`, 1),
		"stay inside the project directory":              strings.Replace(ok, `"prompt": "hi"`, `"promptFile": "../secret.md"`, 1),
		`there is no example "x"`:                        strings.Replace(ok, `"prompt"`, `"example": "x", "prompt"`, 1),
		"add a prompt":                                   strings.Replace(strings.Replace(ok, `"prompt": "hi", `, "", 1), `"agentUrl": "http://localhost:1", `, "", 1),
		"the project has no cases":                       `{"version": 1, "name": "P", "prompt": "hi"}`,
		"case 1":                                         strings.Replace(ok, `"id": "a", `, "", 1),
		`unknown check "reply"`:                          strings.Replace(ok, `"replies"`, `"reply"`, 1),
		"the agent URL must start with http:// or https": strings.Replace(ok, "http://localhost:1", "localhost:1", 1),
	} {
		path := write(t, "p.json", content)
		code, out, errs := tb(t, nil, "test", path)
		if code != Misused || out != "" || !strings.HasPrefix(errs, "tracebench: "+path+": ") || !strings.Contains(errs, want) {
			t.Errorf("want %q, got %d %q", want, code, errs)
		}
	}
}

func TestMisuse(t *testing.T) {
	good := write(t, "p.json", minimal("P", "http://localhost:1"))
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"tset"}, `unknown command "tset"`},
		{[]string{"test"}, "no *.tracebench.json files found"},
		{[]string{"test", good, "--basline", "x"}, "-basline"},
		{[]string{"test", "none.json"}, "none.json: no such file"},
		{[]string{"test", good, good}, `are both called "P"`},
		{[]string{"test", good, "--baseline", "none.json"}, "can't read the baseline"},
		{[]string{"test", good, "--baseline", good}, "save a baseline with --json"},
		{[]string{"test", good, "--junit", "-"}, "--junit needs a file name"},
		{[]string{"test", good, "--json", "none/x.json"}, "the folder none doesn't exist"},
		{[]string{"export"}, "say one project"},
		{[]string{"export", "x", "--server", "localhost"}, "--server must be a URL"},
		{[]string{"import"}, "which file?"},
	} {
		if code, _, errs := tb(t, nil, tt.args...); code != Misused || !strings.Contains(errs, tt.want) {
			t.Errorf("%v: got %d %q", tt.args, code, errs)
		}
	}
}

func TestHelpAndVersion(t *testing.T) {
	for args, want := range map[string]string{
		"help": "Usage:", "--help": "Usage:", "test --help": "--baseline FILE", "export -h": "tracebench export", "import x -h": "tracebench import",
		"version": "tracebench v1.2.3\n", "--version": "tracebench v1.2.3\n",
	} {
		if code, out, errs := tb(t, nil, strings.Fields(args)...); code != OK || errs != "" || !strings.Contains(out, want) {
			t.Errorf("%s: got %d %q %q", args, code, out, errs)
		}
	}
}

func TestCouldNotRun(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	noAgent := strings.Replace(minimal("P", "x"), `"agentUrl": "x", `, "", 1)
	for name, tt := range map[string]struct {
		file, want string
		env        map[string]string
	}{
		"unreachable agent": {minimal("P", gone.URL), "couldn't reach your agent", nil},
		"no model":          {noAgent, "needs a real model or your own agent", nil},
		"bad model":         {noAgent, "can't use x", map[string]string{"MODEL": "x"}},
	} {
		results := filepath.Join(t.TempDir(), "r.json")
		code, _, errs := tb(t, tt.env, "test", write(t, "p.json", tt.file), "--json", results)
		if code != Broken || !strings.Contains(errs, tt.want) {
			t.Errorf("%s: got %d %q", name, code, errs)
		}
		if _, err := os.Stat(results); err == nil {
			t.Errorf("%s: saved results of a run that didn't happen", name)
		}
	}
}

func TestOwnAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"reply": "hello"}`))
	}))
	defer srv.Close()
	one, two := write(t, "1.json", minimal("One", "http://localhost:1")), write(t, "2.json", minimal("Two", "http://localhost:1"))
	// A model that isn't needed isn't looked up.
	db := filepath.Join(t.TempDir(), "kept.db")
	code, out, errs := tb(t, map[string]string{"AGENT_KEY": "s3cret", "MODEL": "x"}, "test", one, "--agent-url", srv.URL, two, "--db", db)
	host := strings.TrimPrefix(srv.URL, "http://")
	want := "One\n\nPASS  A\n\n1 of 1 passed  model agent at " + host + "\n\nTwo\n\nPASS  A\n\n1 of 1 passed  model agent at " + host + "\n"
	if code != OK || out != want {
		t.Fatalf("got %d\n%s%s", code, out, errs)
	}
	if code, _, errs = tb(t, nil, "test", one, "--agent-url", srv.URL); code != Broken || !strings.Contains(errs, "401") {
		t.Fatalf("got %d %s", code, errs)
	}

	// The runs were kept, without the examples of a new server and without the key.
	st, err := store.Open(db, "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	all, err := st.Projects(t.Context())
	if err != nil || len(all) != 2 {
		t.Fatalf("got %d projects, %v", len(all), err)
	}
	for _, p := range all {
		if has, err := st.HasSecret(t.Context(), store.AgentKey(p.ID)); has || err != nil {
			t.Errorf("%s kept the agent's key (%v)", p.Name, err)
		}
		if runs, err := st.EvalTraces(t.Context(), p.ID); err != nil || len(runs) != 1 {
			t.Errorf("%s has %d runs, %v", p.Name, len(runs), err)
		}
	}
}

func TestInterrupt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = r.Body.Read(make([]byte, 1024))
		cancel()
		<-r.Context().Done()
	}))
	defer srv.Close()
	code, out, errs := tbWith(t, ctx, nil, "test", write(t, "p.json", minimal("P", srv.URL)))
	if code != Interrupted || out != "" || errs != "tracebench: interrupted\n" {
		t.Fatalf("got %d %q %q", code, out, errs)
	}
}

func TestExportAndImport(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "server.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := api.New(t.Context(), st, agent.SimModel{}, static.Dist(), project.English)
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()

	code, exported, errs := tb(t, nil, "export", "Refund store", "--server", hs.URL+"/")
	if code != OK || strings.Contains(exported, "createdAt") || strings.Contains(exported, "traceId") {
		t.Fatalf("got %d %s\n%s", code, errs, exported)
	}
	path := write(t, "p.json", exported)
	// The example's second prompt fails four of its tests, here and in the server.
	if code, out, errs := tb(t, nil, "test", path); code != Failed || !strings.Contains(out, "4 of 8 passed") {
		t.Fatalf("got %d\n%s%s", code, out, errs)
	}

	code, out, errs := tb(t, nil, "import", example, "--server", hs.URL)
	if code != OK || !strings.HasPrefix(out, "Refund store: "+hs.URL+"/projects/") {
		t.Fatalf("got %d %q %q", code, out, errs)
	}
	if code, _, errs = tb(t, nil, "export", "Refund store", "--server", hs.URL); code != Misused || !strings.Contains(errs, "2 projects are called") {
		t.Fatalf("got %d %q", code, errs)
	}
	id := strings.TrimSpace(out[strings.LastIndex(out, "/")+1:])
	code, exported, _ = tb(t, nil, "export", id, "--server", hs.URL)
	if code != OK {
		t.Fatalf("got %d", code)
	}
	want, err := load(example, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := load(write(t, "p.json", exported), ""); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("the project changed on the way: %v\n%s", err, exported)
	}

	if code, _, errs = tb(t, nil, "export", "nope", "--server", hs.URL); code != Misused || !strings.Contains(errs, "no project") {
		t.Fatalf("got %d %q", code, errs)
	}
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	if code, _, errs = tb(t, nil, "import", example, "--server", other.URL); code != Broken || !strings.Contains(errs, "doesn't look like TraceBench") {
		t.Fatalf("got %d %q", code, errs)
	}
}

func TestOutputStaysOnItsLine(t *testing.T) {
	r := projectResult{Project: "P", Model: "agent at x", Failed: 1, Cases: []caseResult{{Title: "A", CostUnknown: true, Checks: []checkResult{{Label: "Replies", Got: "x\n::error::hi\x1b[31m"}}}}}
	var b bytes.Buffer
	r.print(&b, nil)
	if want := "FAIL  A\n        Replies: x ::error::hi [31m\n\n0 of 1 passed  model agent at x\n"; b.String() != want {
		t.Fatalf("got %q", b.String())
	}
}

func TestInitDiscoverFilterAndList(t *testing.T) {
	dir := t.TempDir()
	// Run inside temp dir to test init + auto-discovery with 0 args.
	t.Chdir(dir)
	if err := os.WriteFile(".gitignore", []byte("node_modules/\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Scaffold example project so simulated model can run it directly.
	code, out, errs := tb(t, nil, "init", "--example", "refunds")
	if code != OK || !strings.Contains(out, "evals/refund-store.tracebench.json") || !strings.Contains(out, "Updated .gitignore") {
		t.Fatalf("init failed: %d\n%s%s", code, out, errs)
	}
	gi, _ := os.ReadFile(".gitignore")
	if !strings.Contains(string(gi), ".tracebench/") {
		t.Fatalf("expected .tracebench/ in .gitignore, got %q", string(gi))
	}
	// Running again without --force fails.
	if code, _, errs := tb(t, nil, "init", "--example", "refunds"); code != Misused || !strings.Contains(errs, "already exists") {
		t.Fatalf("expected misuse on overwrite, got %d %q", code, errs)
	}

	// --list auto-discovers evals/refund-store.tracebench.json without running a model.
	code, out, errs = tb(t, nil, "test", "--list")
	if code != OK || !strings.Contains(out, "Refund store") || !strings.Contains(out, "Simple refund") {
		t.Fatalf("test --list failed: %d\n%s%s", code, out, errs)
	}

	// --filter runs only matching cases and works with baseline without false "removed" warnings.
	basePath := filepath.Join(t.TempDir(), "base.json")
	if code, _, errs := tb(t, nil, "test", "--json", basePath); code != OK && code != Failed {
		t.Fatalf("baseline run failed: %d %q", code, errs)
	}
	code, out, errs = tb(t, nil, "test", "--filter", "outside the refund window", "--baseline", basePath)
	if code != OK || !strings.Contains(out, "1 of 1 passed") || strings.Contains(out, "no longer in the file") {
		t.Fatalf("filtered baseline failed: %d\n%s%s", code, out, errs)
	}

	// Unmatched filter returns Misused.
	if code, _, errs := tb(t, nil, "test", "--filter", "does-not-exist"); code != Misused || !strings.Contains(errs, "no tests matched") {
		t.Fatalf("expected misuse on empty filter, got %d %q", code, errs)
	}
}

type namedFakeModel struct {
	name  string
	reply string
	cost  float64
}

func (m namedFakeModel) Name() string    { return m.name }
func (m namedFakeModel) Simulated() bool { return false }
func (m namedFakeModel) Next(_ context.Context, _ project.Setup, _ []agent.Message) (agent.Turn, error) {
	return agent.Turn{Model: m.name, LatencyMs: 120, CostUSD: m.cost, Decision: agent.Decision{Reply: m.reply}}, nil
}

func TestMultiModelComparison(t *testing.T) {
	file := write(t, "agent.tracebench.json", `{
  "version": 1,
  "name": "Greeter",
  "prompt": "Say hello cleanly.",
  "tools": [],
  "cases": [
    {"id": "hi", "title": "Says hello", "message": "Hi", "expect": "", "checks": [{"kind": "reply_contains", "text": "hello"}]}
  ]
}`)
	var out, errs bytes.Buffer
	app := App{
		Version: "v1.2.3",
		Stdout:  &out,
		Stderr:  &errs,
		Getenv:  func(string) string { return "" },
		Model:   func(context.Context) (agent.Model, error) { return agent.SimModel{}, nil },
		ModelByName: func(_ context.Context, name string) (agent.Model, error) {
			switch name {
			case "model-a":
				return namedFakeModel{name: "model-a", reply: "Hello there!", cost: 0.01}, nil
			case "model-b":
				return namedFakeModel{name: "model-b", reply: "Goodbye!", cost: 0.001}, nil
			default:
				return nil, errors.New("unknown model " + name)
			}
		},
	}
	code := app.Run(context.Background(), []string{"test", "--models", "model-a,model-b", file})
	if code != Failed {
		t.Fatalf("want Failed (model-b fails), got %d\n%s%s", code, out.String(), errs.String())
	}
	text := out.String()
	for _, want := range []string{"[model-a]", "[model-b]", "Model comparison (Greeter):", "model-a", "1/1", "model-b", "0/1"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in output:\n%s", want, text)
		}
	}
}

func TestPublishShareAndPRComment(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "srv.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := api.New(ctx, st, agent.SimModel{}, static.Dist(), project.English)
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()

	prFile := filepath.Join(t.TempDir(), "pr-comment.md")
	env := map[string]string{
		"GITHUB_HEAD_REF":   "feat/refund-limit",
		"GITHUB_SHA":        "1234567890abcdef",
		"GITHUB_REF":        "refs/pull/42/merge",
		"GITHUB_ACTOR":      "hector",
		"GITHUB_SERVER_URL": "https://github.com",
		"GITHUB_REPOSITORY": "acme/agent",
		"GITHUB_RUN_ID":     "999",
	}
	code, out, errs := tb(t, env, "test", example, "--publish", hs.URL, "--share", "--pr-comment", prFile)
	if code != OK {
		t.Fatalf("publish run failed: %d\n%s%s", code, out, errs)
	}
	if !strings.Contains(out, "shared report: "+hs.URL+"/share/") {
		t.Fatalf("expected share url in stdout:\n%s", out)
	}
	mdBytes, err := os.ReadFile(prFile)
	if err != nil {
		t.Fatal(err)
	}
	md := string(mdBytes)
	for _, want := range []string{"TraceBench Eval Report — Passed", "PR `#42`", "Branch `feat/refund-limit`", "Commit `12345678`", "[View report](" + hs.URL + "/share/"} {
		if !strings.Contains(md, want) {
			t.Fatalf("missing %q in PR comment:\n%s", want, md)
		}
	}
}
