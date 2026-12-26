package api

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
)

func TestInstaller(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the installer is a shell script")
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s, err := New(t.Context(), st, agent.SimModel{}, fstest.MapFS{"index.html": {Data: []byte("app")}}, project.English)
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(s.Handler())
	defer hs.Close()
	for _, path := range []string{"/install.sh", "/download/" + downloads[0]} {
		if w := get(s.Handler(), "http://localhost"+path); w.Code != 404 {
			t.Errorf("%s without downloads: got %d", path, w.Code)
		}
	}

	dir := t.TempDir()
	if err := s.SetDownloads(dir); err == nil {
		t.Error("took an empty folder")
	}
	command := pack([]byte("#!/bin/sh\necho fake \"$@\"\n"), 9)
	write := func(data []byte) {
		for _, name := range downloads {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(command)
	if err := s.SetDownloads(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "private"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := get(s.Handler(), "http://localhost/download/private"); w.Code != 404 {
		t.Errorf("gave a file that isn't a download: %d", w.Code)
	}

	bin := filepath.Join(t.TempDir(), "with space", "bin")
	install := func(args ...string) (string, error) {
		cmd := exec.Command("sh", append([]string{"-s", "--"}, args...)...)
		cmd.Stdin = strings.NewReader(get(s.Handler(), "http://localhost/install.sh").Body.String())
		cmd.Env = append(os.Environ(), "TRACEBENCH_BIN="+bin)
		detach(cmd) // a terminal, if there is one, would be asked for the key
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := install(hs.URL + "/"); err != nil || !strings.Contains(out, "connect "+hs.URL+"\n") {
		t.Fatalf("got %v, %s", err, out)
	}
	installed := filepath.Join(bin, "tracebench")
	if out, err := exec.Command(installed, "version").Output(); err != nil || string(out) != "fake version\n" {
		t.Errorf("got %q, %v", out, err)
	}
	for _, args := range [][]string{nil, {"http://example.com"}, {"http://localhost.example.com"}} {
		if out, err := install(args...); err == nil || !strings.Contains(out, "https://") {
			t.Errorf("%v: got %v, %s", args, err, out)
		}
	}
	// A bad download keeps the command that was there, and leaves nothing else.
	write(command[:len(command)/2])
	if out, err := install(hs.URL); err == nil {
		t.Errorf("installed half a file: %s", out)
	}
	if out, _ := exec.Command(installed, "version").Output(); string(out) != "fake version\n" {
		t.Errorf("broke the command that was there: %q", out)
	}
	if left, _ := os.ReadDir(bin); len(left) != 1 {
		t.Errorf("left %v", left)
	}
}
