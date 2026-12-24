package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"
)

const (
	ShareTrace   = "trace"
	ShareVersion = "version"
)

type Share struct {
	Token     string `json:"token"`
	Kind      string `json:"kind"` // trace | version
	TargetID  string `json:"targetId"`
	OwnerID   string `json:"-"`
	ProjectID string `json:"projectId,omitempty"`
	CreatedAt int64  `json:"createdAt"`
	CreatedBy string `json:"createdBy,omitempty"`
}

func randomShareToken() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// CreateShare returns an existing share link for (kind, targetID) in the current namespace
// or creates a new one.
func (s *Store) CreateShare(ctx context.Context, kind, targetID, projectID, createdBy string) (Share, error) {
	if kind != ShareTrace && kind != ShareVersion {
		return Share{}, errors.New("share kind must be trace or version")
	}
	sh := Share{
		Token:     randomShareToken(),
		Kind:      kind,
		TargetID:  targetID,
		OwnerID:   s.user,
		ProjectID: projectID,
		CreatedAt: time.Now().UnixMilli(),
		CreatedBy: createdBy,
	}
	// Asked for twice at once, it is still one link.
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var existing Share
		err := tx.QueryRowContext(ctx, `SELECT token, kind, target_id, owner_id, project_id, created_at, created_by
			FROM shares WHERE owner_id = ? AND kind = ? AND target_id = ?`, s.user, kind, targetID).
			Scan(&existing.Token, &existing.Kind, &existing.TargetID, &existing.OwnerID, &existing.ProjectID, &existing.CreatedAt, &existing.CreatedBy)
		if err == nil {
			sh = existing
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO shares (token, kind, target_id, owner_id, project_id, created_at, created_by)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			sh.Token, sh.Kind, sh.TargetID, sh.OwnerID, sh.ProjectID, sh.CreatedAt, sh.CreatedBy)
		return err
	})
	return sh, err
}

// SharedItem is a link with what it leads to, for the list where links are revoked.
type SharedItem struct {
	Share
	Name    string `json:"name"`              // of the run, or of the project of a version
	Version int    `json:"version,omitempty"` // its number
}

// Shares lists the links that still lead somewhere, newest first.
func (s *Store) Shares(ctx context.Context) ([]SharedItem, error) {
	rows, err := s.reads.QueryContext(ctx, `SELECT h.token, h.kind, h.target_id, h.project_id, h.created_at, h.created_by,
			COALESCE(json_extract(t.data, '$.name'), json_extract(p.data, '$.name'), ''), COALESCE(v.n, 0)
		FROM shares h
		LEFT JOIN traces t ON h.kind = 'trace' AND t.id = h.target_id AND t.user_id = h.owner_id
		LEFT JOIN projects p ON h.kind = 'version' AND p.id = h.project_id AND p.user_id = h.owner_id
		LEFT JOIN prompts v ON h.kind = 'version' AND v.id = CAST(h.target_id AS INTEGER) AND v.project_id = p.id
		WHERE h.owner_id = ? AND (t.id IS NOT NULL OR v.id IS NOT NULL) ORDER BY h.created_at DESC, h.token`, s.user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SharedItem{}
	for rows.Next() {
		var i SharedItem
		if err := rows.Scan(&i.Token, &i.Kind, &i.TargetID, &i.ProjectID, &i.CreatedAt, &i.CreatedBy, &i.Name, &i.Version); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// ShareByToken resolves a public share token regardless of the caller's namespace.
func (s *Store) ShareByToken(ctx context.Context, token string) (Share, error) {
	var sh Share
	err := s.reads.QueryRowContext(ctx, `SELECT token, kind, target_id, owner_id, project_id, created_at, created_by
		FROM shares WHERE token = ?`, token).
		Scan(&sh.Token, &sh.Kind, &sh.TargetID, &sh.OwnerID, &sh.ProjectID, &sh.CreatedAt, &sh.CreatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return Share{}, ErrNotFound
	}
	return sh, err
}

// DeleteShare revokes a share link belonging to the current namespace.
func (s *Store) DeleteShare(ctx context.Context, token string) error {
	return changed(s.db.ExecContext(ctx, `DELETE FROM shares WHERE token = ? AND owner_id = ?`, token, s.user))
}
