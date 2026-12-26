package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/api"
	"tracebench/internal/project"
	"tracebench/internal/store"
)

// planned is a model of a plan, which answers what it is told.
type planned struct {
	name string
	next func(context.Context, []agent.Message) (agent.Turn, error)
}

func (p planned) Name() string    { return p.name }
func (p planned) Simulated() bool { return false }
func (p planned) Next(ctx context.Context, _ project.Setup, msgs []agent.Message) (agent.Turn, error) {
	return p.next(ctx, msgs)
}

type person struct {
	t       *testing.T
	url     string
	session string
}

func (p person) call(method, path string, in, out any) int {
	p.t.Helper()
	body, _ := json.Marshal(in)
	req, _ := http.NewRequest(method, p.url+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "tracebench_session", Value: p.session})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			p.t.Fatalf("%s: %s", path, data)
		}
	}
	return res.StatusCode
}

func (p person) until(what string, ok func() bool) {
	p.t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	p.t.Fatal("never happened: " + what)
}

func (p person) connected() bool {
	var out struct{ Connected bool }
	p.call("GET", "/api/account/computer", nil, &out)
	return out.Connected
}

func (p person) key() string {
	var out struct{ Key string }
	p.call("POST", "/api/account/computer", struct{}{}, &out)
	return out.Key
}

func accounts(t *testing.T) (people [2]person) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "db"), strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := api.NewPublic(st, api.GitHub{ClientID: "id", ClientSecret: "s"}, fstest.MapFS{"index.html": {Data: []byte("ok")}}, project.English)
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { srv.Disconnect(); hs.Close() })
	for i, id := range []string{"gh:1", "gh:2"} {
		session, err := st.SignIn(t.Context(), id, id)
		if err != nil {
			t.Fatal(err)
		}
		people[i] = person{t, hs.URL, session}
	}
	// The key is kept in the user's folder.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AppData", t.TempDir())
	return people
}

// connects runs the command until stop.
func connects(t *testing.T, key string, model planned, args ...string) (stop func() (int, string)) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var out bytes.Buffer
	code := make(chan int, 1)
	app := App{Stdout: &out, Stderr: &out, Getenv: func(name string) string {
		return map[string]string{"TRACEBENCH_KEY": key}[name]
	}, Sessions: func(context.Context) (map[string]agent.Model, []error) {
		return map[string]agent.Model{model.name: model}, nil
	}}
	go func() { code <- app.Run(ctx, append([]string{"connect"}, args...)) }()
	return func() (int, string) { cancel(); return <-code, out.String() }
}

const plan = "claude-code/claude-opus-5-6"

func TestConnectRunsOnThePlan(t *testing.T) {
	me, other := func() (person, person) { p := accounts(t); return p[0], p[1] }()
	replies := planned{plan, func(_ context.Context, msgs []agent.Message) (agent.Turn, error) {
		if strings.Contains(msgs[len(msgs)-1].Content, "break") {
			return agent.Turn{}, agent.CaseError{Msg: "it broke"}
		}
		return agent.Turn{Decision: agent.Decision{Reply: "Hello from the plan"}, Model: "claude-opus-5-6", TokensIn: 5}, nil
	}}
	if code := me.call("PUT", "/api/account/model", map[string]string{"model": plan}, nil); code != http.StatusUnprocessableEntity {
		t.Errorf("a plan needs a computer: got %d", code)
	}
	stop := connects(t, me.key(), replies, me.url)
	me.until("connected", me.connected)
	if other.connected() {
		t.Error("someone else's computer")
	}
	if code := other.call("PUT", "/api/account/model", map[string]string{"model": plan}, nil); code != http.StatusUnprocessableEntity {
		t.Errorf("used someone else's plan: got %d", code)
	}
	if code := me.call("PUT", "/api/account/model", map[string]string{"model": "codex/other"}, nil); code != http.StatusUnprocessableEntity {
		t.Errorf("a model the computer doesn't have: got %d", code)
	}
	if code := me.call("PUT", "/api/account/model", map[string]string{"model": plan}, nil); code != http.StatusOK {
		t.Fatalf("got %d", code)
	}

	p := project.Project{Name: "Plan", Prompt: "Be kind.", Cases: []project.Case{
		{ID: "good", Title: "Good", Message: "hi", Checks: []project.Check{{Kind: project.ReplyContains, Text: "from the plan"}}},
		{ID: "bad", Title: "Bad", Message: "break", Checks: []project.Check{{Kind: project.ReplyContains, Text: "x"}}}}}
	var saved project.Project
	if code := me.call("POST", "/api/projects", map[string]any{"name": "Plan", "project": p}, &saved); code != http.StatusOK {
		t.Fatalf("got %d", code)
	}
	run := "/api/projects/" + saved.ID + "/versions"
	if code := me.call("POST", run, map[string]string{"text": "Be kinder."}, nil); code != http.StatusOK {
		t.Fatalf("got %d", code)
	}
	var bench struct {
		Versions []struct {
			Results map[string]struct {
				Model  string
				Output string
				Checks []struct{ Pass bool }
			}
		}
	}
	me.call("GET", "/api/projects/"+saved.ID, nil, &bench)
	last := bench.Versions[len(bench.Versions)-1].Results
	if g := last["good"]; g.Model != plan || !g.Checks[0].Pass {
		t.Errorf("got %+v", last)
	}

	if code, out := stop(); code != Interrupted || !strings.Contains(out, plan) {
		t.Errorf("got %d, %s", code, out)
	}
	if me.connected() {
		t.Error("it left without saying so")
	}
	var why struct{ Error string }
	if code := me.call("POST", run, map[string]string{"text": "Again."}, &why); code != http.StatusBadGateway || !strings.Contains(why.Error, "tracebench connect") {
		t.Errorf("got %d, %s", code, why.Error)
	}

	// The next time it needs neither the address nor the key.
	stop = connects(t, "", replies)
	me.until("connected again", me.connected)
	me.key()
	if me.connected() {
		t.Error("a new key must disconnect the computer that had the old one")
	}
	stop()

	// With the old key kept, it asks for the new one.
	var out bytes.Buffer
	ctx, cancel := context.WithCancel(t.Context())
	code := make(chan int, 1)
	app := App{Stdout: &out, Stderr: &out, Stdin: strings.NewReader(me.key() + "\n"), Getenv: func(string) string { return "" },
		Sessions: func(context.Context) (map[string]agent.Model, []error) {
			return map[string]agent.Model{plan: replies}, nil
		}}
	go func() { code <- app.Run(ctx, []string{"connect", me.url}) }()
	me.until("connected with the new key", me.connected)
	cancel()
	<-code
}

func TestConnectStopsWhatNobodyWaitsFor(t *testing.T) {
	me := accounts(t)[0]
	started := make(chan struct{})
	stop := connects(t, me.key(), planned{plan, func(ctx context.Context, _ []agent.Message) (agent.Turn, error) {
		close(started)
		<-ctx.Done()
		return agent.Turn{}, ctx.Err()
	}}, me.url)
	me.until("connected", me.connected)
	me.call("PUT", "/api/account/model", map[string]string{"model": plan}, nil)
	var saved project.Project
	me.call("POST", "/api/projects", map[string]any{"name": "Slow", "project": project.Project{Name: "Slow", Prompt: "p", Cases: []project.Case{
		{ID: "a", Title: "A", Message: "hi", Checks: []project.Check{{Kind: project.ReplyContains, Text: "x"}}}}}}, &saved)
	done := make(chan int, 1)
	go func() {
		done <- me.call("POST", "/api/projects/"+saved.ID+"/versions", map[string]string{"text": "p2"}, nil)
	}()
	<-started
	stop() // the computer goes away in the middle
	select {
	case code := <-done:
		if code != http.StatusBadGateway {
			t.Errorf("got %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run waits for a computer that left")
	}
}

func TestConnectRefuses(t *testing.T) {
	me := accounts(t)[0]
	model := planned{name: plan}
	run := func(key string, args ...string) (int, string) {
		var out bytes.Buffer
		app := App{Stdout: &out, Stderr: &out, Stdin: strings.NewReader("\n"), Getenv: func(string) string { return key },
			Sessions: func(context.Context) (map[string]agent.Model, []error) {
				if key == "no plan" {
					return nil, []error{errors.New("nothing here")}
				}
				return map[string]agent.Model{plan: model}, nil
			}}
		return app.Run(t.Context(), append([]string{"connect"}, args...)), out.String()
	}
	for name, c := range map[string]struct {
		key  string
		args []string
		code int
		want string
	}{
		"in clear":  {"k", []string{"http://example.com"}, Misused, "https://"},
		"no server": {"k", nil, Misused, "which server"},
		"no key":    {"", []string{me.url}, Misused, "TRACEBENCH_KEY"},
		"wrong key": {"k", []string{me.url}, Broken, "create another"},
		"no plan":   {"no plan", []string{me.url}, Broken, "nothing here"},
	} {
		if code, out := run(c.key, c.args...); code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%s: got %d, %s", name, code, out)
		}
	}
	if file, err := connectionFile(); err == nil {
		if _, err := os.Stat(file); err == nil {
			t.Error("kept a key that doesn't work")
		}
	}
}
