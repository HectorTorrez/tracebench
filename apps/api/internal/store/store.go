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
	meta TEXT NOT NULL DEFAULT '',
	passing INTEGER NOT NULL DEFAULT 0,
	total INTEGER NOT NULL DEFAULT 0,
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
	tools TEXT NOT NULL DEFAULT '',
	bytes INTEGER NOT NULL DEFAULT 0,
	case_id TEXT NOT NULL DEFAULT '',
	setup_key TEXT NOT NULL DEFAULT '',
	passed INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS toolsets (
	project_id TEXT NOT NULL,
	id TEXT NOT NULL,
	data TEXT NOT NULL,
	PRIMARY KEY (project_id, id)
);
DROP INDEX IF EXISTS traces_created;
CREATE INDEX IF NOT EXISTS traces_user ON traces(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS traces_user_project ON traces(user_id, project_id, created_at DESC);
CREATE INDEX IF NOT EXISTS traces_usage ON traces(user_id, source, created_at DESC, bytes);
CREATE INDEX IF NOT EXISTS traces_prompt ON traces(prompt_id);
CREATE INDEX IF NOT EXISTS traces_project ON traces(project_id);
CREATE INDEX IF NOT EXISTS traces_scores ON traces(prompt_id, case_id, setup_key, passed) WHERE prompt_id > 0;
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
	connect_key BLOB,
	created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS users_connect ON users(connect_key);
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
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS teams (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	slug TEXT NOT NULL UNIQUE,
	model TEXT NOT NULL DEFAULT '',
	trace_key BLOB UNIQUE,
	created_at INTEGER NOT NULL,
	created_by TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS team_members (
	team_id TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
	user_id TEXT NOT NULL,
	login TEXT NOT NULL,
	role TEXT NOT NULL,
	joined_at INTEGER NOT NULL,
	PRIMARY KEY (team_id, user_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS team_members_user ON team_members(user_id);
CREATE TABLE IF NOT EXISTS team_invites (
	token BLOB PRIMARY KEY,
	team_id TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
	created_by TEXT NOT NULL,
	expires_at INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS shares (
	token TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	target_id TEXT NOT NULL,
	owner_id TEXT NOT NULL,
	project_id TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	created_by TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS shares_target ON shares(owner_id, kind, target_id);
CREATE TABLE IF NOT EXISTS api_tokens (
	id TEXT PRIMARY KEY,
	token BLOB UNIQUE NOT NULL,
	owner_id TEXT NOT NULL,
	name TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	created_by TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS api_tokens_owner ON api_tokens(owner_id);`

type Store struct {
	db    *sql.DB
	reads *sql.DB
	aead  cipher.AEAD
	user  string
	Quota int64
}

func (s *Store) As(user string) *Store { return &Store{s.db, s.reads, s.aead, user, s.Quota} }

type RunMeta struct {
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
	PR     string `json:"pr,omitempty"`
	Author string `json:"author,omitempty"`
	CIURL  string `json:"ciUrl,omitempty"`
	Source string `json:"source,omitempty"`
	Label  string `json:"label,omitempty"`
	Pinned bool   `json:"pinned,omitempty"`
}

type Prompt struct {
	ID        int64    `json:"id"`
	N         int      `json:"n"`
	Text      string   `json:"text"`
	CreatedAt int64    `json:"createdAt"`
	Meta      *RunMeta `json:"meta,omitempty"`
}

func (s *Store) Close() error { return errors.Join(s.reads.Close(), s.db.Close()) }

func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.reads.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.user != "" {
		var exists bool
		if teamID, isTeam := strings.CutPrefix(s.user, TeamPrefix); isTeam {
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM teams WHERE id = ?)`, teamID).Scan(&exists); err != nil {
				return err
			}
		} else {
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = ?)`, s.user).Scan(&exists); err != nil {
				return err
			}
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

func (s *Store) Room(ctx context.Context) error { return s.room(ctx, s.reads) }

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

type Run struct {
	Text   string
	Traces []*trace.Trace
	Meta   *RunMeta
}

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

func changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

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
	rows, err := s.reads.QueryContext(ctx, `SELECT data FROM projects WHERE user_id = ? ORDER BY created_at, rowid`, s.user)
	if err != nil {
		return nil, err
	}
	return scanJSON[project.Project](rows)
}

func (s *Store) Project(ctx context.Context, id string) (project.Project, error) {
	return s.project(ctx, s.reads, id)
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

func (s *Store) DeleteProject(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.deleteRuns(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM secrets WHERE user_id = ? AND name = ?`, s.user, AgentKey(id)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM shares WHERE owner_id = ? AND project_id = ?`, s.user, id); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, `DELETE FROM projects WHERE id = ? AND user_id = ?`, id, s.user))
	})
}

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

func (s *Store) AddVersion(ctx context.Context, projectID, text string, traces []*trace.Trace) (p Prompt, err error) {
	return s.AddVersionWithMeta(ctx, projectID, text, traces, nil)
}

func (s *Store) AddVersionWithMeta(ctx context.Context, projectID, text string, traces []*trace.Trace, meta *RunMeta) (p Prompt, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if err := changed(tx.ExecContext(ctx, `UPDATE projects SET data = json_set(data, '$.prompt', ?) WHERE id = ? AND user_id = ?`, text, projectID, s.user)); err != nil {
			return err
		}
		if p, err = s.addVersion(ctx, tx, projectID, Run{Text: text, Traces: traces, Meta: meta}); err != nil {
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
	p := Prompt{Text: r.Text, CreatedAt: time.Now().UnixMilli(), Meta: r.Meta}
	metaJSON := ""
	if r.Meta != nil {
		if b, err := json.Marshal(r.Meta); err == nil {
			metaJSON = string(b)
		}
	}
	if err := tx.QueryRowContext(ctx, `INSERT INTO prompts (project_id, n, text, created_at, meta)
		VALUES (?1, (SELECT COALESCE(MAX(n), 0) + 1 FROM prompts WHERE project_id = ?1), ?2, ?3, ?4) RETURNING id, n`, projectID, p.Text, p.CreatedAt, metaJSON).Scan(&p.ID, &p.N); err != nil {
		return p, err
	}
	ok := map[string]bool{}
	for _, t := range r.Traces {
		before, seen := ok[t.CaseID]
		ok[t.CaseID] = t.Passed() && (before || !seen)
		t.PromptID, t.ProjectID = p.ID, projectID
		if err := s.save(ctx, tx, t); err != nil {
			return p, err
		}
	}
	passing := 0
	for _, passed := range ok {
		if passed {
			passing++
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE prompts SET passing = ?, total = ? WHERE id = ?`, passing, len(ok), p.ID)
	return p, err
}

func (s *Store) SetVersionMeta(ctx context.Context, projectID string, promptID int64, label *string, pinned *bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := s.project(ctx, tx, projectID); err != nil {
			return err
		}
		if pinned != nil && *pinned {
			rows, err := tx.QueryContext(ctx, `SELECT id, meta FROM prompts WHERE project_id = ? AND id <> ? AND meta <> ''`, projectID, promptID)
			if err != nil {
				return err
			}
			type item struct {
				id   int64
				meta RunMeta
			}
			var unpin []item
			for rows.Next() {
				var id int64
				var raw string
				if err := rows.Scan(&id, &raw); err != nil {
					rows.Close()
					return err
				}
				var m RunMeta
				if json.Unmarshal([]byte(raw), &m) == nil && m.Pinned {
					m.Pinned = false
					unpin = append(unpin, item{id, m})
				}
			}
			rows.Close()
			for _, u := range unpin {
				b, _ := json.Marshal(u.meta)
				if _, err := tx.ExecContext(ctx, `UPDATE prompts SET meta = ? WHERE id = ?`, string(b), u.id); err != nil {
					return err
				}
			}
		}
		var raw string
		err := tx.QueryRowContext(ctx, `SELECT meta FROM prompts WHERE id = ? AND project_id = ?`, promptID, projectID).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var m RunMeta
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &m)
		}
		if label != nil {
			m.Label = strings.TrimSpace(*label)
			if len([]rune(m.Label)) > 48 {
				m.Label = string([]rune(m.Label)[:48])
			}
		}
		if pinned != nil {
			m.Pinned = *pinned
		}
		b, _ := json.Marshal(m)
		_, err = tx.ExecContext(ctx, `UPDATE prompts SET meta = ? WHERE id = ?`, string(b), promptID)
		return err
	})
}

func (s *Store) Prompts(ctx context.Context, projectID string) ([]Prompt, error) {
	rows, err := s.reads.QueryContext(ctx, `SELECT id, n, text, created_at, meta FROM prompts WHERE project_id = ?
		AND project_id NOT IN (SELECT id FROM projects WHERE user_id <> ?) ORDER BY n`, projectID, s.user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Prompt{}
	for rows.Next() {
		var p Prompt
		var metaJSON string
		if err := rows.Scan(&p.ID, &p.N, &p.Text, &p.CreatedAt, &metaJSON); err != nil {
			return nil, err
		}
		if metaJSON != "" {
			var m RunMeta
			if json.Unmarshal([]byte(metaJSON), &m) == nil {
				p.Meta = &m
			}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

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
	if _, err := tx.ExecContext(ctx, `INSERT INTO traces (id, source, project_id, prompt_id, created_at, data, user_id, tools, bytes, case_id, setup_key, passed)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Source, t.ProjectID, t.PromptID, t.CreatedAt, string(data), s.user, tools, size, t.CaseID, t.SetupKey, t.Passed()); err != nil {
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

func saveToolset(ctx context.Context, tx *sql.Tx, projectID, data string) (int, error) {
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO toolsets (project_id, id, data) VALUES (?, ?, ?)`, projectID, toolsetID(data), data)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n) * len(data), err
}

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
		var data []byte
		var v T
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) TracesByIDs(ctx context.Context, ids []string) (map[string]*trace.Trace, error) {
	out := make(map[string]*trace.Trace, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	seen := make(map[string]struct{}, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, s.user)
	marks := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		args = append(args, id)
		marks = append(marks, "?")
	}
	if len(marks) == 0 {
		return out, nil
	}
	inClause := strings.Join(marks, ",")
	rows, err := s.reads.QueryContext(ctx, `SELECT t.id, t.data, s.data FROM traces t LEFT JOIN toolsets s ON s.project_id = t.project_id AND s.id = t.tools WHERE t.user_id = ? AND t.id IN (`+inClause+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	foundIDs := make([]any, 0, len(marks))
	foundMarks := make([]string, 0, len(marks))
	for rows.Next() {
		var id string
		var data []byte
		var tools sql.NullString
		if err := rows.Scan(&id, &data, &tools); err != nil {
			return nil, err
		}
		t := &trace.Trace{}
		if err := json.Unmarshal(data, t); err != nil {
			return nil, err
		}
		if tools.Valid && t.Setup != nil {
			if err := json.Unmarshal([]byte(tools.String), &t.Setup.Tools); err != nil {
				return nil, err
			}
		}
		out[id] = t
		foundIDs = append(foundIDs, id)
		foundMarks = append(foundMarks, "?")
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(foundIDs) == 0 {
		return out, nil
	}
	spanRows, err := s.reads.QueryContext(ctx, `SELECT trace_id, data FROM spans WHERE trace_id IN (`+strings.Join(foundMarks, ",")+`)`, foundIDs...)
	if err != nil {
		return nil, err
	}
	defer spanRows.Close()
	for spanRows.Next() {
		var traceID string
		var data []byte
		if err := spanRows.Scan(&traceID, &data); err != nil {
			return nil, err
		}
		var sp trace.Span
		if err := json.Unmarshal(data, &sp); err != nil {
			return nil, err
		}
		if t := out[traceID]; t != nil {
			t.Spans = append(t.Spans, sp)
		}
	}
	if err := spanRows.Err(); err != nil {
		return nil, err
	}
	for _, t := range out {
		sortSpans(t.Spans)
		if len(t.Spans) > 0 {
			start := t.Spans[0].StartMs
			for i := range t.Spans {
				t.Spans[i].StartMs -= start
				t.Spans[i].EndMs -= start
			}
		}
	}
	return out, nil
}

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
			depth[id] = 0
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

func (s *Store) Trace(ctx context.Context, id string) (*trace.Trace, error) {
	var data string
	var tools sql.NullString
	err := s.reads.QueryRowContext(ctx, `SELECT t.data, s.data FROM traces t LEFT JOIN toolsets s ON s.project_id = t.project_id AND s.id = t.tools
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
	if t.Spans, err = loadSpans(ctx, s.reads, id); err != nil {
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

type Filter struct {
	Source  string
	Service string
	Before  int64
	Search  string
	Failed  *bool
	Project string
	Limit   int
}

func (s *Store) Traces(ctx context.Context, f Filter) ([]trace.Trace, error) {
	where, args := `user_id = ? AND created_at < ?`, []any{s.user, f.Before}
	add := func(clause string, arg any) { where, args = where+` AND `+clause, append(args, arg) }
	if f.Source != "" {
		add(`source = ?`, f.Source)
	}
	if f.Service != "" {
		add(`json_extract(data, '$.service') = ?`, f.Service)
	}
	if f.Project != "" {
		add(`project_id = ?`, f.Project)
	}
	if f.Failed != nil {
		add(`(CASE WHEN COALESCE(json_array_length(data, '$.checks'), 0) > 0 THEN passed = 0 ELSE json_extract(data, '$.status') = 'error' END) = ?`, *f.Failed)
	}
	if text := plain(f.Search); text != "" {
		where += ` AND (instr(plain(json_extract(data, '$.name')), ?) > 0 OR instr(plain(COALESCE(json_extract(data, '$.service'), '')), ?) > 0 OR EXISTS (SELECT 1 FROM spans sp WHERE sp.trace_id = traces.id AND (instr(plain(json_extract(sp.data, '$.name')), ?) > 0 OR instr(plain(json_extract(sp.data, '$.input')), ?) > 0)))`
		args = append(args, text, text, text, text)
	}
	rows, err := s.reads.QueryContext(ctx, `SELECT data FROM traces WHERE `+where+` ORDER BY created_at DESC, rowid DESC LIMIT ?`, append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	return scanJSON[trace.Trace](rows)
}

func (s *Store) DeleteTraces(ctx context.Context, ids []string) (n int, err error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return 0, err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM shares WHERE owner_id = ?1 AND kind = 'trace' AND target_id IN
			(SELECT id FROM traces WHERE user_id = ?1 AND prompt_id = 0 AND id IN (SELECT value FROM json_each(?2)))`, s.user, string(list)); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM traces WHERE user_id = ? AND prompt_id = 0 AND id IN (SELECT value FROM json_each(?))`, s.user, string(list))
		if err != nil {
			return err
		}
		gone, err := res.RowsAffected()
		n = int(gone)
		return err
	})
	return n, err
}

type Score struct {
	N         int   `json:"n"`
	Passing   int   `json:"passing"`
	Total     int   `json:"total"`
	CreatedAt int64 `json:"createdAt"`
}

func (s *Store) Trends(ctx context.Context) (map[string][]Score, error) {
	rows, err := s.reads.QueryContext(ctx, `SELECT v.project_id, v.n, v.passing, v.total, v.created_at
		FROM projects p JOIN prompts v ON v.project_id = p.id WHERE p.user_id = ? ORDER BY v.project_id, v.n`, s.user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Score{}
	for rows.Next() {
		var project string
		var v Score
		if err := rows.Scan(&project, &v.N, &v.Passing, &v.Total, &v.CreatedAt); err != nil {
			return nil, err
		}
		out[project] = append(out[project], v)
	}
	return out, rows.Err()
}

type CaseScore struct {
	CaseID, SetupKey string
	Passed           bool
}

func (s *Store) Latest(ctx context.Context) (map[string][]CaseScore, error) {
	rows, err := s.reads.QueryContext(ctx, `SELECT v.project_id, t.case_id, t.setup_key, MIN(t.passed)
		FROM (SELECT v.project_id, MAX(v.id) AS id FROM projects p JOIN prompts v ON v.project_id = p.id WHERE p.user_id = ? GROUP BY v.project_id) v
		JOIN traces t ON t.prompt_id = v.id AND t.prompt_id > 0
		GROUP BY v.project_id, t.case_id, t.setup_key`, s.user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]CaseScore{}
	for rows.Next() {
		var project string
		var c CaseScore
		if err := rows.Scan(&project, &c.CaseID, &c.SetupKey, &c.Passed); err != nil {
			return nil, err
		}
		out[project] = append(out[project], c)
	}
	return out, rows.Err()
}

func (s *Store) VersionTraces(ctx context.Context, projectID string, promptID int64) ([]trace.Trace, error) {
	rows, err := s.reads.QueryContext(ctx, `SELECT data FROM traces WHERE prompt_id = ? AND project_id = ? AND user_id = ?`, promptID, projectID, s.user)
	if err != nil {
		return nil, err
	}
	return scanJSON[trace.Trace](rows)
}

func (s *Store) EvalTraces(ctx context.Context, projectID string) ([]trace.Trace, error) {
	rows, err := s.reads.QueryContext(ctx, `SELECT data FROM traces WHERE project_id = ? AND prompt_id > 0 AND user_id = ?`, projectID, s.user)
	if err != nil {
		return nil, err
	}
	return scanJSON[trace.Trace](rows)
}
