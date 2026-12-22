package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"tracebench/internal/api"
)

// The test binary is also the server, to try how the process starts and stops.
func TestMain(m *testing.M) {
	if os.Getenv("TRACEBENCH_TEST_SERVER") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestCheckSettings(t *testing.T) {
	key := strings.Repeat("k", 32)
	full := api.GitHub{ClientID: "id", ClientSecret: "s"}
	const local, open = "127.0.0.1:4680", "0.0.0.0:4680"
	for name, c := range map[string]struct {
		gh                  api.GitHub
		secret, addr, model string
		allow               bool
		want                string // empty when it is fine
	}{
		"local":               {addr: local, model: "m"},
		"localhost":           {addr: "localhost:1"},
		"IPv6":                {addr: "[::1]:1"},
		"accounts":            {gh: full, secret: key, addr: open},
		"open":                {addr: open, want: "ALLOW_NO_ACCOUNTS"},
		"every interface":     {addr: ":4680", want: "ALLOW_NO_ACCOUNTS"},
		"a name":              {addr: "tracebench.lan:4680", want: "ALLOW_NO_ACCOUNTS"},
		"open on purpose":     {addr: open, allow: true},
		"no id":               {gh: api.GitHub{ClientSecret: "s"}, secret: key, addr: local, want: "GITHUB_CLIENT_ID"},
		"only the secret key": {secret: key, addr: open, allow: true, want: "GITHUB_CLIENT_ID"},
		"no client secret":    {gh: api.GitHub{ClientID: "id"}, secret: key, addr: open, want: "GITHUB_CLIENT_SECRET"},
		"no secret key":       {gh: full, addr: open, want: "SECRET_KEY"},
		"with a model":        {gh: full, secret: key, addr: open, model: "m", want: "MODEL"},
	} {
		err := checkSettings(c.gh, c.secret, c.addr, c.model, c.allow)
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func serverCommand(t *testing.T, env ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append([]string{"TRACEBENCH_TEST_SERVER=1", "LOCALE=en", "PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}, env...)
	return cmd
}

func TestPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	db := filepath.Join(t.TempDir(), "x.db")
	out, err := serverCommand(t, "ADDR="+ln.Addr().String(), "DB_PATH="+db).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "already in use") || !strings.Contains(string(out), "ADDR") || strings.Contains(string(out), "TraceBench on") {
		t.Errorf("got %v %s", err, out)
	}
}

// startServer returns the address and a channel that closes when the process ends.
func startServer(t *testing.T, db string) (base string, cmd *exec.Cmd, ended chan struct{}) {
	t.Helper()
	cmd = serverCommand(t, "ADDR=127.0.0.1:0", "DB_PATH="+db)
	logs, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	lines := bufio.NewReader(logs)
	line, _ := lines.ReadString('\n')
	base = regexp.MustCompile(`http://[^ ]+`).FindString(line)
	if base == "" || !strings.Contains(line, db) {
		t.Fatalf("got %q", line)
	}
	ended = make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, lines)
		_ = cmd.Wait()
		close(ended)
	}()
	return base, cmd, ended
}

func call(t *testing.T, method, url, body string, out any) int {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	if out != nil {
		_ = json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func TestStoppingWaitsForRuns(t *testing.T) {
	asked, release := make(chan struct{}, 2), make(chan struct{})
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked <- struct{}{}
		<-release
		_, _ = io.WriteString(w, `{"reply":"hi"}`)
	}))
	defer external.Close()
	db := filepath.Join(t.TempDir(), "test.db")
	base, cmd, ended := startServer(t, db)
	var p struct{ ID string }
	call(t, "POST", base+"/api/projects", `{"name":"Mine","agentUrl":"`+external.URL+`"}`, &p)
	at := "/api/projects/" + p.ID
	project := `{"name":"Mine","agentUrl":"` + external.URL + `","cases":[{"id":"a","title":"A","message":"hi","checks":[{"kind":"replies"}]}]}`
	if code := call(t, "PUT", base+at, project, nil); code != 200 {
		t.Fatalf("got %d", code)
	}
	versions := func(base string) int {
		var b struct{ Versions []any }
		call(t, "GET", base+at, "", &b)
		return len(b.Versions)
	}

	done := make(chan int, 1)
	go func() { done <- call(t, "POST", base+at+"/versions", `{"text":"p"}`, nil) }()
	<-asked
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-ended:
		t.Fatal("it left without waiting for the run")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if code := <-done; code != 200 {
		t.Errorf("the run got %d", code)
	}
	<-ended

	// The version is there, and a second signal doesn't wait.
	release = make(chan struct{})
	defer close(release)
	base, cmd, ended = startServer(t, db)
	if n := versions(base); n != 1 {
		t.Errorf("got %d versions", n)
	}
	go func() { call(t, "POST", base+at+"/versions", `{"text":"p"}`, nil) }()
	<-asked
	_ = cmd.Process.Signal(syscall.SIGINT)
	time.Sleep(200 * time.Millisecond)
	_ = cmd.Process.Signal(syscall.SIGINT)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("a second signal should end the process")
	}
}
