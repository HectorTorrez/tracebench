package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"tracebench/internal/trace"
)

// schemaVersion goes up with every change to the tables or to what they hold.
const schemaVersion = 6

const (
	// In a write-ahead log, "normal" can't corrupt the database: a power cut can only lose the
	// last moments.
	pragmas    = "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-16384)&_pragma=temp_store(MEMORY)"
	maxReaders = 8
)

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("plain", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		text, _ := args[0].(string)
		return plain(text), nil
	})
}

// plain is a text to search without minding capitals or accents.
func plain(text string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.TrimSpace(text)) {
		if !unicode.Is(unicode.M, r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// addProjects upgrades a database from before projects existed, when everything
// belonged to the refund store.
const addProjects = `
ALTER TABLE prompts RENAME TO old_prompts;
CREATE TABLE prompts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	project_id TEXT NOT NULL,
	n INTEGER NOT NULL,
	text TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	UNIQUE (project_id, n)
);
INSERT INTO prompts (id, project_id, n, text, created_at) SELECT id, 'refunds', n, text, created_at FROM old_prompts;
DROP TABLE old_prompts;
ALTER TABLE traces ADD COLUMN project_id TEXT NOT NULL DEFAULT '';
UPDATE traces SET project_id = 'refunds', data = json_set(data, '$.projectId', 'refunds') WHERE source = 'demo';`

// Open encrypts the secrets it stores with secretKey, or with a key file next to the
// database when it is empty.
func Open(path, secretKey string) (*Store, error) {
	if err := createPrivate(path); err != nil {
		return nil, err
	}
	// Writes take the lock from the start: a transaction that reads first and writes later
	// fails at once if another process wrote in between, however long the timeout is.
	db, err := sql.Open("sqlite", path+"?_txlock=immediate&"+pragmas)
	if err != nil {
		return nil, err
	}
	// SQLite has a single writer; one connection avoids lock errors entirely. With a write-ahead
	// log, reads don't wait for it, so they have connections of their own.
	db.SetMaxOpenConns(1)
	reads, err := sql.Open("sqlite", path+"?_pragma=query_only(1)&"+pragmas)
	if err != nil {
		db.Close()
		return nil, err
	}
	reads.SetMaxOpenConns(maxReaders)
	reads.SetMaxIdleConns(maxReaders)
	s := &Store{db: db, reads: reads}
	if err = s.tx(context.Background(), migrate); err == nil {
		s.aead, err = newCipher(path, secretKey)
	}
	if err != nil {
		s.Close()
		var se *sqlite.Error
		if errors.As(err, &se) && se.Code() == sqlite3.SQLITE_NOTADB {
			return nil, fmt.Errorf("%s is not a TraceBench database: set DB_PATH to another file", path)
		}
		return nil, fmt.Errorf("can't open the database %s: %w", path, err)
	}
	return s, nil
}

// createPrivate makes sure that only the server's user can read the database, which has
// prompts and traces in clear. SQLite gives its other files the same mode.
func createPrivate(path string) error {
	if dir := filepath.Dir(path); dir != "." {
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the folder %s doesn't exist: create it or change DB_PATH", dir)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("can't open the database: %w", err)
	}
	f.Close()
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Chmod(name, 0o600) // not possible for a file of another user, and no reason to stop
	}
	return nil
}

func migrate(tx *sql.Tx) error {
	var version, old int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > schemaVersion {
		return errors.New("it was made by a newer version of TraceBench: update TraceBench or set DB_PATH to another file")
	}
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'prompts'`).Scan(&old); err != nil {
		return err
	}
	if version == 0 && old > 0 {
		if _, err := tx.Exec(addProjects); err != nil {
			return err
		}
	}
	for _, c := range []struct{ table, column, kind string }{
		{"projects", "user_id", `TEXT NOT NULL DEFAULT ''`}, // data from before accounts belongs to the user ""
		{"traces", "user_id", `TEXT NOT NULL DEFAULT ''`},
		{"traces", "tools", `TEXT NOT NULL DEFAULT ''`},
		{"traces", "bytes", `INTEGER NOT NULL DEFAULT 0`},
		{"prompts", "meta", `TEXT NOT NULL DEFAULT ''`},
		{"prompts", "passing", `INTEGER NOT NULL DEFAULT 0`},
		{"prompts", "total", `INTEGER NOT NULL DEFAULT 0`},
		{"traces", "case_id", `TEXT NOT NULL DEFAULT ''`},
		{"traces", "setup_key", `TEXT NOT NULL DEFAULT ''`},
		{"traces", "passed", `INTEGER NOT NULL DEFAULT 0`},
		{"users", "connect_key", `BLOB`},
	} {
		var exists, has int
		if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(name = ?), 0) FROM pragma_table_info(?)`, c.column, c.table).Scan(&exists, &has); err != nil {
			return err
		}
		if exists > 0 && has == 0 {
			if _, err := tx.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.column + ` ` + c.kind); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(schema); err != nil {
		return err
	}
	if version < 3 {
		if err := splitToolsets(tx); err != nil {
			return err
		}
		if _, err := tx.Exec(`
			UPDATE projects SET data = json_set(data, '$.revision', 1) WHERE json_extract(data, '$.revision') IS NULL;
			UPDATE traces SET bytes = octet_length(traces.data) + (SELECT COALESCE(SUM(octet_length(spans.data)), 0) FROM spans WHERE trace_id = traces.id);`); err != nil {
			return err
		}
	}
	if version < 5 {
		if err := fillScores(tx); err != nil {
			return err
		}
	}
	_, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion))
	return err
}

// fillScores copies the score of the runs saved before it had columns of its own.
func fillScores(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT id, project_id, json_remove(data, '$.setup') FROM traces WHERE source = 'demo'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var runs []trace.Trace
	for rows.Next() {
		var id, project, data string
		if err := rows.Scan(&id, &project, &data); err != nil {
			return err
		}
		var t trace.Trace
		if err := json.Unmarshal([]byte(data), &t); err != nil {
			return err
		}
		t.ID, t.ProjectID = id, project
		if t.SetupKey == "" {
			t.FillSetup()
		}
		runs = append(runs, trace.Trace{ID: id, CaseID: t.CaseID, SetupKey: t.SetupKey, Checks: []trace.Check{{Pass: t.Passed()}}})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range runs {
		if _, err := tx.Exec(`UPDATE traces SET case_id = ?, setup_key = ?, passed = ? WHERE id = ?`, t.CaseID, t.SetupKey, t.Passed(), t.ID); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`UPDATE prompts SET (passing, total) = (SELECT COALESCE(SUM(ok), 0), COUNT(*) FROM
		(SELECT MIN(passed) AS ok FROM traces WHERE prompt_id = prompts.id AND prompt_id > 0 GROUP BY case_id))`)
	return err
}

// splitToolsets takes the tools out of the runs saved with a whole copy of them.
func splitToolsets(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT id, project_id FROM traces WHERE tools = '' AND json_type(data, '$.setup.tools') = 'array'
		AND project_id IN (SELECT id FROM projects)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var runs [][2]string
	for rows.Next() {
		var r [2]string
		if err := rows.Scan(&r[0], &r[1]); err != nil {
			return err
		}
		runs = append(runs, r)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range runs {
		var tools string
		if err := tx.QueryRow(`SELECT json_extract(data, '$.setup.tools') FROM traces WHERE id = ?`, r[0]).Scan(&tools); err != nil {
			return err
		}
		if _, err := saveToolset(context.Background(), tx, r[1], tools); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE traces SET tools = ?, data = json_remove(data, '$.setup.tools') WHERE id = ?`, toolsetID(tools), r[0]); err != nil {
			return err
		}
	}
	return nil
}
