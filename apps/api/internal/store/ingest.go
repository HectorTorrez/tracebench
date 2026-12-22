package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

	"tracebench/internal/trace"
)

// Limits says how much a user can send. Zero means no limit.
type Limits struct {
	TraceSpans int // in one trace
	TraceBytes int
	Traces     int   // how many to keep: the oldest go first
	Bytes      int64 // the same, by size
}

// received is a trace as it is stored, with what the next batch needs to extend it
// without reading its spans again.
type received struct {
	trace.Trace
	FirstMs float64    `json:"firstMs"`
	LastMs  float64    `json:"lastMs"`
	Head    trace.Span `json:"head"` // the span that names the trace, without its contents
}

// add updates the totals with spans the trace didn't have.
func (t *received) add(spans []trace.Span) {
	part := trace.Trace{Spans: spans}
	part.Summarize()
	if t.SpanCount == 0 {
		t.FirstMs, t.LastMs, t.Status = spans[0].StartMs, spans[0].EndMs, part.Status
	}
	t.SpanCount += part.SpanCount
	t.TokensIn += part.TokensIn
	t.TokensOut += part.TokensOut
	t.CostUSD += part.CostUSD
	if part.Status == "error" {
		t.Status = part.Status
	}
	names := make([]trace.Span, 0, len(spans)+1)
	if t.Head.ID != "" {
		names = append(names, t.Head)
	}
	for _, sp := range spans {
		t.FirstMs, t.LastMs = min(t.FirstMs, sp.StartMs), max(t.LastMs, sp.EndMs)
		names = append(names, trace.Span{ID: sp.ID, ParentID: sp.ParentID, Name: sp.Name, StartMs: sp.StartMs, EndMs: sp.EndMs})
	}
	t.DurationMs, t.CreatedAt = t.LastMs-t.FirstMs, int64(t.FirstMs)
	// The first root names the trace or, until one arrives, the first span.
	sortSpans(names)
	t.Head = names[0]
	for _, sp := range names {
		if sp.ParentID == "" {
			t.Head = sp
			break
		}
	}
	t.Name = t.Head.Name
}

// Ingest merges spans into their traces. Exporters send a trace in several batches, in any
// order and sometimes twice. It returns how many spans were left out because of the limits.
func (s *Store) Ingest(ctx context.Context, traces []*trace.Trace, lim Limits) (rejected int, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		rejected = 0
		for _, t := range traces {
			ok, err := s.merge(ctx, tx, t, lim)
			if err != nil {
				return err
			}
			if !ok {
				rejected += len(t.Spans)
			}
		}
		return s.prune(ctx, tx, lim)
	})
	return rejected, err
}

func (s *Store) merge(ctx context.Context, tx *sql.Tx, in *trace.Trace, lim Limits) (ok bool, err error) {
	id := s.receivedID(in.ID)
	var source, data string
	var size int
	err = tx.QueryRowContext(ctx, `SELECT source, data, bytes FROM traces WHERE id = ?`, id).Scan(&source, &data, &size)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if source == trace.SourceDemo {
		return false, nil // never let outside data rewrite a demo run
	}
	t := &received{Trace: *in}
	t.ID, t.Spans = id, nil
	if exists {
		if err := json.Unmarshal([]byte(data), t); err != nil {
			return false, err
		}
		size -= len(data)
	}

	find, err := tx.PrepareContext(ctx, `SELECT data FROM spans WHERE trace_id = ? AND id = ?`)
	if err != nil {
		return false, err
	}
	defer find.Close()
	latest := map[string]trace.Span{} // the last one wins when a batch repeats a span
	for _, sp := range in.Spans {
		latest[sp.ID] = sp
	}
	var added []trace.Span
	write := map[string]string{}
	replaced := false
	for _, sp := range latest {
		b, err := json.Marshal(sp)
		if err != nil {
			return false, err
		}
		var old string
		err = find.QueryRowContext(ctx, id, sp.ID).Scan(&old)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			added = append(added, sp)
		case err != nil:
			return false, err
		case old == string(b):
			continue // sent again
		default:
			replaced = true
		}
		write[sp.ID] = string(b)
		size += len(b) - len(old)
	}
	if len(write) == 0 {
		return true, nil
	}
	if lim.TraceSpans > 0 && t.SpanCount+len(added) > lim.TraceSpans || lim.TraceBytes > 0 && size > lim.TraceBytes {
		return false, nil
	}
	if exists && (replaced || t.Head.ID == "") {
		// The totals can't be corrected without the other spans. This is rare: a span that
		// changed, or a trace saved before its totals could be extended.
		known, err := loadSpans(ctx, tx, id)
		if err != nil {
			return false, err
		}
		added = added[:0]
		for _, sp := range known {
			if _, ok := latest[sp.ID]; !ok {
				added = append(added, sp)
			}
		}
		for _, sp := range latest {
			added = append(added, sp)
		}
		t.SpanCount, t.TokensIn, t.TokensOut, t.CostUSD, t.Head = 0, 0, 0, 0, trace.Span{}
	}
	t.add(added)

	b, err := json.Marshal(t)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO traces (id, source, created_at, data, user_id, bytes) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data = excluded.data, created_at = excluded.created_at, bytes = excluded.bytes`,
		id, trace.SourceOTLP, t.CreatedAt, string(b), s.user, size+len(b)); err != nil {
		return false, err
	}
	for spanID, data := range write {
		if _, err := tx.ExecContext(ctx, `INSERT INTO spans (trace_id, id, data) VALUES (?, ?, ?)
			ON CONFLICT(trace_id, id) DO UPDATE SET data = excluded.data`, id, spanID, data); err != nil {
			return false, err
		}
	}
	return true, nil
}

// receivedID keeps the trace ids that two accounts happen to send apart.
func (s *Store) receivedID(id string) string {
	if s.user == "" {
		return id
	}
	return hex.EncodeToString(hash(s.user + "\x00" + id)[:16])
}

// prune keeps the newest received traces, and the ones that cases came from.
func (s *Store) prune(ctx context.Context, tx *sql.Tx, lim Limits) error {
	if lim.Traces == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM traces WHERE id IN (
			SELECT id FROM (SELECT id, ROW_NUMBER() OVER newest AS n, SUM(bytes) OVER newest AS total FROM traces
				WHERE user_id = ?1 AND source = 'otlp' WINDOW newest AS (ORDER BY created_at DESC, id ROWS UNBOUNDED PRECEDING))
			WHERE n > ?2 OR (?3 > 0 AND total > ?3))
		AND id NOT IN (SELECT json_extract(c.value, '$.traceId') FROM projects, json_each(projects.data, '$.cases') c
			WHERE projects.user_id = ?1 AND json_extract(c.value, '$.traceId') IS NOT NULL)`, s.user, lim.Traces, lim.Bytes)
	return err
}
