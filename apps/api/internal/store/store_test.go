package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newStore(t *testing.T) *Store { return open(t, filepath.Join(t.TempDir(), "test.db")) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (s *Store) count(t *testing.T, query string) (n int) {
	t.Helper()
	must(t, s.db.QueryRow(query).Scan(&n))
	return n
}

func raw(t *testing.T, path string, statements string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	must(t, err)
	defer db.Close()
	_, err = db.Exec(statements)
	must(t, err)
}

var tools = []project.Tool{{Name: "look", Params: []project.Param{}, Responses: []project.Response{{Result: strings.Repeat("x", 5000)}}}}

func run(id string, spans ...trace.Span) *trace.Trace {
	return &trace.Trace{ID: id, Source: trace.SourceDemo, CaseID: "a", Setup: &project.Setup{Tools: tools, Case: project.Case{ID: "a"}},
		SetupKey: "k", Checks: []trace.Check{}, Spans: spans}
}

func TestOpenRefusesWhatItCantRead(t *testing.T) {
	dir := t.TempDir()
	newer, text := filepath.Join(dir, "newer.db"), filepath.Join(dir, "notes.txt")
	raw(t, newer, `PRAGMA user_version = 99`)
	must(t, os.WriteFile(text, []byte(strings.Repeat("not a database ", 100)), 0o600))
	for path, want := range map[string]string{
		newer:                                 "newer version",
		text:                                  "is not a TraceBench database",
		filepath.Join(dir, "missing", "x.db"): "doesn't exist",
	} {
		if s, err := Open(path, ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", path, err)
			if err == nil {
				s.Close()
			}
		}
	}
	db, err := sql.Open("sqlite", newer)
	must(t, err)
	defer db.Close()
	var version int
	must(t, db.QueryRow(`PRAGMA user_version`).Scan(&version))
	if version != 99 {
		t.Errorf("the newer database was changed to %d", version)
	}
}

func TestDatabaseIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	must(t, os.WriteFile(path, nil, 0o644)) // from before
	s := open(t, path)
	_, err := s.AddProject(t.Context(), project.Project{ID: "p"})
	must(t, err)
	files, _ := filepath.Glob(path + "*")
	if len(files) != 4 {
		t.Fatalf("got %v", files)
	}
	for _, f := range files {
		if info, err := os.Stat(f); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, info.Mode(), err)
		}
	}
}

// The tables as version 2 made them, with the tools inside every run.
func TestUpgradeMovesTheToolsOutOfTheRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	var inserts strings.Builder
	for i := range 3 {
		r := run(fmt.Sprintf("r%d", i))
		r.ProjectID, r.PromptID = "p", 1
		data, _ := json.Marshal(r)
		fmt.Fprintf(&inserts, "INSERT INTO traces VALUES ('r%d', 'demo', 'p', 1, 1, '%s', '');\n", i, data)
	}
	raw(t, path, `
		CREATE TABLE projects (id TEXT PRIMARY KEY, created_at INTEGER NOT NULL, data TEXT NOT NULL, user_id TEXT NOT NULL DEFAULT '');
		CREATE TABLE prompts (id INTEGER PRIMARY KEY AUTOINCREMENT, project_id TEXT NOT NULL, n INTEGER NOT NULL, text TEXT NOT NULL, created_at INTEGER NOT NULL, UNIQUE (project_id, n));
		CREATE TABLE traces (id TEXT PRIMARY KEY, source TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', prompt_id INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, data TEXT NOT NULL, user_id TEXT NOT NULL DEFAULT '');
		CREATE TABLE spans (trace_id TEXT NOT NULL REFERENCES traces(id) ON DELETE CASCADE, id TEXT NOT NULL, data TEXT NOT NULL, PRIMARY KEY (trace_id, id)) WITHOUT ROWID;
		INSERT INTO projects VALUES ('p', 1, '{"id":"p","name":"P","prompt":"x","tools":[],"cases":[],"createdAt":1}', '');
		INSERT INTO prompts VALUES (1, 'p', 1, 'x', 1);
		INSERT INTO traces VALUES ('orphan', 'demo', 'gone', 0, 1, '{"id":"orphan","setup":{"tools":[{"name":"look"}],"case":{"id":"a"}}}', '');
		INSERT INTO spans VALUES ('orphan', 's', '{"id":"s"}');
		PRAGMA user_version = 2;`+inserts.String())
	for range 2 {
		s, err := Open(path, "")
		must(t, err)
		if n := s.count(t, `SELECT COUNT(*) FROM toolsets`); n != 1 {
			t.Errorf("got %d toolsets", n)
		}
		if n := s.count(t, `SELECT MAX(octet_length(data)) FROM traces`); n > 1000 {
			t.Errorf("a run still takes %d bytes", n)
		}
		for _, id := range []string{"r0", "r2", "orphan"} {
			tr, err := s.Trace(t.Context(), id)
			must(t, err)
			if len(tr.Setup.Tools) != 1 || tr.Setup.Tools[0].Name != "look" || tr.Setup.Case.ID != "a" {
				t.Errorf("%s lost its setup: %+v", id, tr.Setup)
			}
		}
		if p, err := s.Project(t.Context(), "p"); err != nil || p.Revision != 1 || p.Name != "P" {
			t.Errorf("got %+v %v", p, err)
		}
		if n := s.count(t, `SELECT COUNT(*) FROM traces WHERE bytes <> octet_length(data) + (SELECT COALESCE(SUM(octet_length(spans.data)), 0) FROM spans WHERE trace_id = traces.id)`); n != 0 {
			t.Errorf("%d traces have the wrong size", n)
		}
		s.Close()
	}
}

func TestToolsAreStoredOncePerProject(t *testing.T) {
	s := newStore(t)
	_, err := s.AddProject(t.Context(), project.Project{ID: "p"})
	must(t, err)
	for v := range 3 {
		_, err := s.AddVersion(t.Context(), "p", "x", []*trace.Trace{run(fmt.Sprint(v, "a")), run(fmt.Sprint(v, "b"))})
		must(t, err)
	}
	if n := s.count(t, `SELECT SUM(bytes) FROM traces`); n > 2*5000 {
		t.Errorf("6 runs with the same 5 KB of tools take %d bytes", n)
	}
	tr, err := s.Trace(t.Context(), "2b")
	must(t, err)
	if len(tr.Setup.Tools) != 1 || len(tr.Setup.Tools[0].Responses[0].Result) != 5000 {
		t.Errorf("got %+v", tr.Setup)
	}
	must(t, s.DeleteProject(t.Context(), "p"))
	if n := s.count(t, `SELECT (SELECT COUNT(*) FROM toolsets) + (SELECT COUNT(*) FROM traces) + (SELECT COUNT(*) FROM prompts)`); n != 0 {
		t.Errorf("%d rows left", n)
	}
	if err := s.AddFork(t.Context(), &trace.Trace{ID: "f", ProjectID: "p"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a fork of a deleted project was saved: %v", err)
	}
	if err := s.ResetProject(t.Context(), project.Project{ID: "p"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a reset brought the project back: %v", err)
	}
}

func TestTwoProcessesWait(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	stores := []*Store{open(t, path), open(t, path)}
	_, err := stores[0].AddProject(t.Context(), project.Project{ID: "p"})
	must(t, err)
	var wg sync.WaitGroup
	for _, s := range stores {
		wg.Go(func() {
			for range 100 {
				if _, err := s.UpdateProject(t.Context(), "p", func(*project.Project) error { return nil }); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	if p, _ := stores[0].Project(t.Context(), "p"); p.Revision != 201 {
		t.Errorf("got revision %d", p.Revision)
	}
}

func span(id, parent string, start, end float64) trace.Span {
	return trace.Span{ID: id, ParentID: parent, Name: "span " + id, Kind: trace.KindLLM, Status: "ok", StartMs: start, EndMs: end, TokensIn: 10}
}

func export(id string, spans ...trace.Span) []*trace.Trace {
	return []*trace.Trace{{ID: id, Source: trace.SourceOTLP, Checks: []trace.Check{}, Spans: spans}}
}

func (s *Store) ingest(t *testing.T, lim Limits, traces []*trace.Trace) int {
	t.Helper()
	rejected, err := s.Ingest(t.Context(), traces, lim)
	must(t, err)
	return rejected
}

func TestBatchesAddUp(t *testing.T) {
	s := newStore(t)
	failed := span("c", "a", 1500.25, 1900.5)
	failed.Status = "error"
	check := func(spans, tokens int, name string, duration float64) {
		t.Helper()
		tr, err := s.Trace(t.Context(), "t")
		must(t, err)
		if tr.SpanCount != spans || len(tr.Spans) != spans || tr.TokensIn != tokens || tr.Name != name || tr.DurationMs != duration {
			t.Errorf("got %d (%d) spans, %d tokens, %q, %v ms", tr.SpanCount, len(tr.Spans), tr.TokensIn, tr.Name, tr.DurationMs)
		}
	}
	twice := span("b", "a", 1200, 1300)
	s.ingest(t, Limits{}, export("t", twice, twice))
	check(1, 10, "span b", 100)
	s.ingest(t, Limits{}, export("t", failed))
	check(2, 20, "span b", 700.5)
	s.ingest(t, Limits{}, export("t", failed)) // a retry
	check(2, 20, "span b", 700.5)
	s.ingest(t, Limits{}, export("t", span("a", "", 1000, 1800)))
	check(3, 30, "span a", 900.5)
	if tr, _ := s.Trace(t.Context(), "t"); tr.Status != "error" || tr.CreatedAt != 1000 {
		t.Errorf("got %s at %d", tr.Status, tr.CreatedAt)
	}
	// A span that changed: what it had said before no longer counts.
	s.ingest(t, Limits{}, export("t", span("c", "a", 1500, 1600)))
	check(3, 30, "span a", 800)
	if tr, _ := s.Trace(t.Context(), "t"); tr.Status != "ok" {
		t.Errorf("got %s", tr.Status)
	}
	// A trace saved by an earlier version, without what is needed to extend it.
	_, err := s.db.Exec(`UPDATE traces SET data = json_remove(data, '$.head', '$.firstMs', '$.lastMs')`)
	must(t, err)
	s.ingest(t, Limits{}, export("t", span("d", "a", 1900, 2000)))
	check(4, 40, "span a", 1000)
}

func TestIngestWritesOnlyWhatArrives(t *testing.T) {
	s := newStore(t)
	var many []trace.Span
	for i := range 2000 {
		many = append(many, span(fmt.Sprint(i), "root", float64(i), float64(i+1)))
	}
	s.ingest(t, Limits{}, export("t", many...))
	before := s.count(t, `SELECT total_changes()`)
	s.ingest(t, Limits{}, export("t", span("new", "root", 5000, 5001)))
	if n := s.count(t, `SELECT total_changes()`) - before; n != 2 {
		t.Errorf("one span wrote %d rows", n)
	}
}

func TestReceivedTracesHaveLimits(t *testing.T) {
	s := newStore(t)
	lim := Limits{TraceSpans: 2, TraceBytes: 2000, Traces: 3}
	s.ingest(t, lim, export("t", span("a", "", 1, 2), span("b", "a", 1, 2)))
	if n := s.ingest(t, lim, export("t", span("c", "a", 1, 2))); n != 1 {
		t.Errorf("%d spans rejected over the span limit", n)
	}
	large := span("a", "", 1, 2)
	large.Input = strings.Repeat("x", 3000)
	if n := s.ingest(t, lim, export("u", large)); n != 1 {
		t.Errorf("%d spans rejected over the size limit", n)
	}
	if tr, err := s.Trace(t.Context(), "t"); err != nil || len(tr.Spans) != 2 {
		t.Errorf("got %+v %v", tr, err)
	}

	// The oldest go first, except the ones that cases came from.
	_, err := s.AddProject(t.Context(), project.Project{ID: "p", Cases: []project.Case{{ID: "c", TraceID: "t"}}})
	must(t, err)
	for i := range 6 {
		at := float64(100 * (i + 1))
		s.ingest(t, lim, export(fmt.Sprint("n", i), span("a", "", at, at)))
	}
	list, err := s.Traces(t.Context(), Filter{Source: trace.SourceOTLP, Before: 1 << 40, Limit: 100})
	must(t, err)
	if len(list) != 4 || list[0].ID != "n5" || list[2].ID != "n3" || list[3].ID != "t" {
		t.Errorf("got %d traces", len(list))
	}
	lim.Bytes = 1
	s.ingest(t, lim, export("z", span("a", "", 9000, 9000)))
	if list, _ = s.Traces(t.Context(), Filter{Source: trace.SourceOTLP, Before: 1 << 40, Limit: 100}); len(list) != 1 {
		t.Errorf("got %d traces over the total size", len(list))
	}
}

func TestNothingIsSavedForADeletedAccount(t *testing.T) {
	s := newStore(t)
	_, err := s.SignIn(t.Context(), "u", "someone")
	must(t, err)
	u, ctx := s.As("u"), t.Context()
	_, err = u.AddProject(ctx, project.Project{ID: "p"}, Run{Text: "x", Traces: []*trace.Trace{run("r")}})
	must(t, err)
	must(t, u.SetModel(ctx, "m", "k"))
	must(t, u.DeleteUser(ctx))
	_, add := u.AddProject(ctx, project.Project{ID: "q"})
	_, version := u.AddVersion(ctx, "p", "x", nil)
	_, ingest := u.Ingest(ctx, export("t", span("a", "", 1, 2)), Limits{})
	for name, err := range map[string]error{"project": add, "version": version, "ingest": ingest, "model": u.SetModel(ctx, "m", "k"),
		"agent key": u.SetAgentKey(ctx, "p", "k"), "fork": u.AddFork(ctx, run("f"))} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	for _, table := range []string{"projects", "prompts", "traces", "spans", "toolsets", "secrets", "users", "sessions"} {
		if n := s.count(t, `SELECT COUNT(*) FROM `+table); n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
}

func TestQuota(t *testing.T) {
	s := newStore(t)
	s.Quota = 10_000
	_, err := s.AddProject(t.Context(), project.Project{ID: "p"})
	must(t, err)
	large := span("a", "", 1, 2)
	large.Input = strings.Repeat("x", 9000)
	if _, err := s.AddVersion(t.Context(), "p", "x", []*trace.Trace{run("r", large)}); !errors.Is(err, ErrFull) {
		t.Fatalf("got %v", err)
	}
	if n := s.count(t, `SELECT (SELECT COUNT(*) FROM traces) + (SELECT COUNT(*) FROM prompts)`); n != 0 {
		t.Error("a version over the quota was saved")
	}
}
