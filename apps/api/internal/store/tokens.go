package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"strings"
	"time"
)

type APIToken struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt int64  `json:"createdAt"`
	CreatedBy string `json:"createdBy,omitempty"`
}

// CreateAPIToken creates a Bearer token scoped to the current namespace (personal, team,
// or local "") for CI publishing and automation. The raw token is returned only once.
func (s *Store) CreateAPIToken(ctx context.Context, name, createdBy string) (tok APIToken, raw string, err error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return tok, "", errors.New("the token needs a name")
	}
	if len([]rune(name)) > 80 {
		return tok, "", errors.New("the token name is too long")
	}
	tok = APIToken{
		ID:        randomHex(5),
		Name:      name,
		CreatedAt: time.Now().UnixMilli(),
		CreatedBy: createdBy,
	}
	raw = "tb_ci_" + rand.Text()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO api_tokens (id, token, owner_id, name, created_at, created_by)
			VALUES (?, ?, ?, ?, ?, ?)`, tok.ID, hash(raw), s.user, tok.Name, tok.CreatedAt, tok.CreatedBy)
		return err
	})
	return tok, raw, err
}

// APITokens lists all tokens for the current namespace.
func (s *Store) APITokens(ctx context.Context) ([]APIToken, error) {
	rows, err := s.reads.QueryContext(ctx, `SELECT id, name, created_at, created_by FROM api_tokens WHERE owner_id = ? ORDER BY created_at DESC`, s.user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		var t APIToken
		if err := rows.Scan(&t.ID, &t.Name, &t.CreatedAt, &t.CreatedBy); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteAPIToken revokes a token in the current namespace.
func (s *Store) DeleteAPIToken(ctx context.Context, id string) error {
	return changed(s.db.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ? AND owner_id = ?`, id, s.user))
}

// OwnerByAPIToken resolves a raw Bearer CI token to its owning namespace.
func (s *Store) OwnerByAPIToken(ctx context.Context, raw string) (ownerID string, err error) {
	err = s.reads.QueryRowContext(ctx, `SELECT owner_id FROM api_tokens WHERE token = ?`, hash(raw)).Scan(&ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return ownerID, err
}
