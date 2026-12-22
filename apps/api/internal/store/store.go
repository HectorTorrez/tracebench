// Package store persists projects, prompt versions, traces and accounts in SQLite.
package store

import (
	"cmp"
	"context"
	"crypto/cipher"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

var (
	ErrNotFound = errors.New("not found")
	ErrFull     = errors.New("your account is full: delete a project you don't need")
)

const schema = `
CREATE TABLE IF NOT EXISTS projects (
	id TEXT PRIMARY KEY,
	created_at INTEGER NOT NULL,
	data TEXT NOT NULL,
	user_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS projects_user ON projects(user_id);
CREATE TABLE IF NOT EXISTS prompts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	project_id TEXT NOT NULL,
	n INTEGER NOT NULL,
	text TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	UNIQUE (project_id, n)
);
CREATE TABLE IF NOT EXISTS traces (
	id TEXT PRIMARY KEY,
	source TEXT NOT NULL,
	project_id TEXT NOT NULL DEFAULT '',
	prompt_id INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	data TEXT NOT NULL,
	user_id TEXT NOT NULL DEFAULT '',
	tools TEXT NOT NULL DEFAULT '', -- the toolset taken out of data, if any
	bytes INTEGER NOT NULL DEFAULT 0 -- what it takes with its spans
);
CREATE TABLE IF NOT EXISTS toolsets (
	project_id TEXT NOT NULL,
	id TEXT NOT NULL,
	data TEXT NOT NULL,
	PRIMARY KEY (project_id, id)
);
DROP INDEX IF EXISTS traces_created;
CREATE INDEX IF NOT EXISTS traces_user ON traces(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS traces_usage ON traces(user_id, source, created_at DESC, bytes);
CREATE INDEX IF NOT EXISTS traces_prompt ON traces(prompt_id);
CREATE INDEX IF NOT EXISTS traces_project ON traces(project_id);
CREATE TABLE IF NOT EXISTS spans (
	trace_id TEXT NOT NULL REFERENCES traces(id) ON DELETE CASCADE,
	id TEXT NOT NULL,
	data TEXT NOT NULL,
	PRIMARY KEY (trace_id, id)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS users (
	id TEXT PRIMARY KEY,
	login TEXT NOT NULL,
	model TEXT NOT NULL DEFAULT '',
	trace_key BLOB UNIQUE,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
	token BLOB PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS secrets (
	user_id TEXT NOT NULL,
	name TEXT NOT NULL,
	value BLOB NOT NULL,
	PRIMARY KEY (user_id, name)
) WITHOUT ROWID;`

// Store reads and writes the data of one user. Without accounts everything belongs
// to the user "".
type Store struct {
	db   *sql.DB
	aead cipher.AEAD
	user string
	// Quota is how many bytes of traces a user can keep. Zero means no limit.
	Quota int64
}

// As returns the same database limited to another user's data.
func (s *Store) As(user string) *Store { return &Store{s.db, s.aead, user, s.Quota} }

type Prompt struct {
	ID        int64  `json:"id"`
	N         int    `json:"n"`
	Text      string `json:"text"`
	CreatedAt int64  `json:"createdAt"`
}

func (s *Store) Close() error { return s.db.Close() }

// Ping reports whether the database answers.
func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.db.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

// tx is how everything that belongs to a user is written, so nothing can arrive after
// the account was deleted.
func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.user != "" {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = ?)`, s.user).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Room returns ErrFull when the user has no space left.
func (s *Store) Room(ctx context.Context) error { return s.room(ctx, s.db) }

func (s *Store) room(ctx context.Context, q queryer) error {
	if s.Quota == 0 {
		return nil
	}
	var used int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(bytes), 0) FROM traces WHERE user_id = ?`, s.user).Scan(&used)
	if err == nil && used > s.Quota {
		err = ErrFull
	}
	return err
}

// Run is a prompt with the traces of its eval run.
type Run struct {
	Text   string
	Traces []*trace.Trace
}

// AddProject creates a project, with its first versions if it has any.
func (s *Store) AddProject(ctx context.Context, p project.Project, runs ...Run) (project.Project, error) {
	p.Revision = 1
	err := s.tx(ctx, func(tx *sql.Tx) error {
		data, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO projects (id, created_at, data, user_id) VALUES (?, ?, ?, ?)`, p.ID, p.CreatedAt, string(data), s.user); err != nil {
			return err
		}
		return s.addRuns(ctx, tx, p.ID, runs)
	})
	return p, err
}

// changed reports ErrNotFound when a statement touched nothing, which is also what
// happens to rows of another user.
func changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateProject changes a project's current definition in one step. Runs are not touched.
func (s *Store) UpdateProject(ctx context.Context, id string, fn func(*project.Project) error) (p project.Project, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		p, err = s.update(ctx, tx, id, fn)
		return err
	})
	return p, err
}

func (s *Store) update(ctx context.Context, tx *sql.Tx, id string, fn func(*project.Project) error) (project.Project, error) {
	p, err := s.project(ctx, tx, id)
	if err != nil {
		return p, err
	}
	old := p
	if err := fn(&p); err != nil {
		return p, err
	}
	p.ID, p.CreatedAt, p.Revision = old.ID, old.CreatedAt, old.Revision+1
	// The key was meant for the server it was saved for.
	if origin(old.AgentURL) != origin(p.AgentURL) {
		if err := s.setSecret(ctx, tx, AgentKey(id), ""); err != nil {
			return p, err
		}
	}
	data, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	return p, changed(tx.ExecContext(ctx, `UPDATE projects SET data = ? WHERE id = ? AND user_id = ?`, string(data), id, s.user))
}

// origin is the scheme, host and port of a URL.
func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	scheme, port := strings.ToLower(u.Scheme), u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	return scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

func (s *Store) Projects(ctx context.Context) ([]project.Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT data FROM projects WHERE user_id = ? ORDER BY created_at, rowid`, s.user)
	if err != nil {
		return nil, err
	}
	return scanJSON[project.Project](rows)
}

func (s *Store) Project(ctx context.Context, id string) (project.Project, error) {
	return s.project(ctx, s.db, id)
}

func (s *Store) project(ctx context.Context, q queryer, id string) (project.Project, error) {
	rows, err := q.QueryContext(ctx, `SELECT data FROM projects WHERE id = ? AND user_id = ?`, id, s.user)
	if err != nil {
		return project.Project{}, err
	}
	found, err := scanJSON[project.Project](rows)
	if err == nil && len(found) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return project.Project{}, err
	}
	return found[0], nil
}

// DeleteProject removes a project with its versions and runs.
func (s *Store) DeleteProject(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.deleteRuns(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM secrets WHERE user_id = ? AND name = ?`, s.user, AgentKey(id)); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, `DELETE FROM projects WHERE id = ? AND user_id = ?`, id, s.user))
	})
}

// ResetProject replaces a project's definition, versions and runs.
func (s *Store) ResetProject(ctx context.Context, p project.Project, runs ...Run) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.deleteRuns(ctx, tx, p.ID); err != nil {
			return err
		}
		if _, err := s.update(ctx, tx, p.ID, func(cur *project.Project) error { *cur = p; return nil }); err != nil {
			return err
		}
		return s.addRuns(ctx, tx, p.ID, runs)
	})
}

func (s *Store) deleteRuns(ctx context.Context, tx *sql.Tx, projectID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM traces WHERE project_id = ? AND user_id = ?`, projectID, s.user); err != nil {
		return err
	}
	for _, table := range []string{"prompts", "toolsets"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE project_id = ?1
			AND NOT EXISTS (SELECT 1 FROM projects WHERE id = ?1 AND user_id <> ?2)`, projectID, s.user); err != nil {
			return err
		}
	}
	return nil
}

// AddVersion saves a prompt together with the traces of its eval run, and makes it
// the project's current prompt.
func (s *Store) AddVersion(ctx context.Context, projectID, text string, traces []*trace.Trace) (p Prompt, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		// Not found means it was deleted while the cases ran.
		if err := changed(tx.ExecContext(ctx, `UPDATE projects SET data = json_set(data, '$.prompt', ?) WHERE id = ? AND user_id = ?`, text, projectID, s.user)); err != nil {
			return err
		}
		if p, err = s.addVersion(ctx, tx, projectID, Run{text, traces}); err != nil {
			return err
		}
		return s.room(ctx, tx)
	})
	return p, err
}

func (s *Store) addRuns(ctx context.Context, tx *sql.Tx, projectID string, runs []Run) error {
	for _, r := range runs {
		if _, err := s.addVersion(ctx, tx, projectID, r); err != nil {
			return err
		}
	}
	return s.room(ctx, tx)
}

func (s *Store) addVersion(ctx context.Context, tx *sql.Tx, projectID string, r Run) (Prompt, error) {
	p := Prompt{Text: r.Text, CreatedAt: time.Now().UnixMilli()}
	if err := tx.QueryRowContext(ctx, `INSERT INTO prompts (project_id, n, text, created_at)
		VALUES (?1, (SELECT COALESCE(MAX(n), 0) + 1 FROM prompts WHERE project_id = ?1), ?2, ?3) RETURNING id, n`, projectID, p.Text, p.CreatedAt).Scan(&p.ID, &p.N); err != nil {
		return p, err
	}
	for _, t := range r.Traces {
		t.PromptID, t.ProjectID = p.ID, projectID
		if err := s.save(ctx, tx, t); err != nil {
			return p, err
		}
	}
	return p, nil
}

// Prompts lists a project's versions, oldest first.
func (s *Store) Prompts(ctx context.Context, projectID string) ([]Prompt, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, n, text, created_at FROM prompts WHERE project_id = ?
		AND project_id NOT IN (SELECT id FROM projects WHERE user_id <> ?) ORDER BY n`, projectID, s.user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Prompt{}
	for rows.Next() {
		var p Prompt
		if err := rows.Scan(&p.ID, &p.N, &p.Text, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// save adds a run. Its tools are kept apart, because every run of a project usually has
// the same ones and they can be large.
func (s *Store) save(ctx context.Context, tx *sql.Tx, t *trace.Trace) error {
	head, tools, size := *t, "", 0
	head.Spans = nil
	if t.Setup != nil && t.ProjectID != "" {
		setup := *t.Setup
		data, err := json.Marshal(setup.Tools)
		if err != nil {
			return err
		}
		added, err := saveToolset(ctx, tx, t.ProjectID, string(data))
		if err != nil {
			return err
		}
		tools, size = toolsetID(string(data)), added
		setup.Tools, head.Setup = nil, &setup
	}
	data, err := json.Marshal(head)
	if err != nil {
		return err
	}
	spans := make([]string, len(t.Spans))
	size += len(data)
	for i, sp := range t.Spans {
		b, err := json.Marshal(sp)
		if err != nil {
			return err
		}
		spans[i] = string(b)
		size += len(b)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO traces (id, source, project_id, prompt_id, created_at, data, user_id, tools, bytes) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Source, t.ProjectID, t.PromptID, t.CreatedAt, string(data), s.user, tools, size); err != nil {
		return err
	}
	for i, sp := range t.Spans {
		if _, err := tx.ExecContext(ctx, `INSERT INTO spans (trace_id, id, data) VALUES (?, ?, ?)`, t.ID, sp.ID, spans[i]); err != nil {
			return err
		}
	}
	return nil
}

func toolsetID(data string) string { return hex.EncodeToString(hash(data)[:16]) }

// saveToolset returns how many bytes it added: none if the project already had it.
func saveToolset(ctx context.Context, tx *sql.Tx, projectID, data string) (int, error) {
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO toolsets (project_id, id, data) VALUES (?, ?, ?)`, projectID, toolsetID(data), data)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n) * len(data), err
}

// AddFork saves a run that belongs to no version, unless its project was deleted meanwhile.
func (s *Store) AddFork(ctx context.Context, t *trace.Trace) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if t.ProjectID != "" {
			if _, err := s.project(ctx, tx, t.ProjectID); err != nil {
				return err
			}
		}
		if err := s.save(ctx, tx, t); err != nil {
			return err
		}
		return s.room(ctx, tx)
	})
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func loadSpans(ctx context.Context, q queryer, id string) ([]trace.Span, error) {
	rows, err := q.QueryContext(ctx, `SELECT data FROM spans WHERE trace_id = ?`, id)
	if err != nil {
		return nil, err
	}
	return scanJSON[trace.Span](rows)
}

func scanJSON[T any](rows *sql.Rows) ([]T, error) {
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var data string
		var v T
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(data), &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// sortSpans orders by start. Some clocks only have milliseconds, so ties are common:
// parents go before their children, and among siblings the one that ended first.
func sortSpans(spans []trace.Span) {
	parent := make(map[string]string, len(spans))
	for _, s := range spans {
		parent[s.ID] = s.ParentID
	}
	depth := make(map[string]int, len(spans))
	for _, s := range spans {
		var path []string
		id := s.ID
		for {
			if _, done := depth[id]; done {
				break
			}
			up, here := parent[id]
			if !here {
				break
			}
			depth[id] = 0 // ends the walk if the parents form a cycle
			path = append(path, id)
			id = up
		}
		for i := len(path) - 1; i >= 0; i-- {
			if up, ok := depth[parent[path[i]]]; ok {
				depth[path[i]] = up + 1
			}
		}
	}
	slices.SortFunc(spans, func(a, b trace.Span) int {
		return cmp.Or(cmp.Compare(a.StartMs, b.StartMs), cmp.Compare(depth[a.ID], depth[b.ID]), cmp.Compare(a.EndMs, b.EndMs), cmp.Compare(a.ID, b.ID))
	})
}

// Trace loads a trace with its spans, timed from the start of the trace.
func (s *Store) Trace(ctx context.Context, id string) (*trace.Trace, error) {
	var data string
	var tools sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT t.data, s.data FROM traces t LEFT JOIN toolsets s ON s.project_id = t.project_id AND s.id = t.tools
		WHERE t.id = ? AND t.user_id = ?`, id, s.user).Scan(&data, &tools)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t := &trace.Trace{}
	if err := json.Unmarshal([]byte(data), t); err != nil {
		return nil, err
	}
	if tools.Valid && t.Setup != nil {
		if err := json.Unmarshal([]byte(tools.String), &t.Setup.Tools); err != nil {
			return nil, err
		}
	}
	if t.Spans, err = loadSpans(ctx, s.db, id); err != nil {
		return nil, err
	}
	sortSpans(t.Spans)
	if len(t.Spans) > 0 {
		start := t.Spans[0].StartMs
		for i := range t.Spans {
			t.Spans[i].StartMs -= start
			t.Spans[i].EndMs -= start
		}
	}
	return t, nil
}

// Traces lists traces from before a time in unix ms, newest first. An empty source means
// all. Like every list of traces, it leaves out the spans and the tools of the setup.
func (s *Store) Traces(ctx context.Context, source string, before int64, limit int) ([]trace.Trace, error) {
	where, args := `user_id = ? AND created_at < ?`, []any{s.user, before}
	if source != "" {
		where, args = where+` AND source = ?`, append(args, source)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT data FROM traces WHERE `+where+` ORDER BY created_at DESC, rowid DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	return scanJSON[trace.Trace](rows)
}

// VersionTraces returns the runs of one version.
func (s *Store) VersionTraces(ctx context.Context, projectID string, promptID int64) ([]trace.Trace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT data FROM traces WHERE prompt_id = ? AND project_id = ? AND user_id = ?`, promptID, projectID, s.user)
	if err != nil {
		return nil, err
	}
	return scanJSON[trace.Trace](rows)
}

// EvalTraces returns the traces that belong to a project's versions, without forks.
func (s *Store) EvalTraces(ctx context.Context, projectID string) ([]trace.Trace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT data FROM traces WHERE project_id = ? AND prompt_id > 0 AND user_id = ?`, projectID, s.user)
	if err != nil {
		return nil, err
	}
	return scanJSON[trace.Trace](rows)
}
