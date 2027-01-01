package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

const sessionLife = 30 * 24 * time.Hour

var ErrSecret = errors.New("a saved key can't be read because the server's secret changed: save it again")

type User struct {
	ID    string `json:"-"`
	Login string `json:"login"`
	Model string `json:"model"`
}

func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func (s *Store) SignIn(ctx context.Context, id, login string) (token string, err error) {
	token = rand.Text()
	now := time.Now()
	return token, s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, now.UnixMilli()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO users (id, login, created_at) VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET login = excluded.login`, id, login, now.UnixMilli()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sessions (token, user_id, expires_at) VALUES (?, ?, ?)`, hash(token), id, now.Add(sessionLife).UnixMilli())
		return err
	})
}

func (s *Store) SignOut(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token = ?`, hash(token))
	return err
}

func (s *Store) UserBySession(ctx context.Context, token string) (User, error) {
	return s.findUser(ctx, `id = (SELECT user_id FROM sessions WHERE token = ? AND expires_at > ?)`, hash(token), time.Now().UnixMilli())
}

func (s *Store) UserByTraceKey(ctx context.Context, key string) (User, error) {
	return s.findUser(ctx, `trace_key = ?`, hash(key))
}

func (s *Store) findUser(ctx context.Context, where string, args ...any) (u User, err error) {
	err = s.reads.QueryRowContext(ctx, `SELECT id, login, model FROM users WHERE `+where, args...).Scan(&u.ID, &u.Login, &u.Model)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return u, err
}

func (s *Store) NewTraceKey(ctx context.Context) (string, error) {
	key := "tb_" + rand.Text()
	return key, changed(s.db.ExecContext(ctx, `UPDATE users SET trace_key = ? WHERE id = ?`, hash(key), s.user))
}

func (s *Store) NewConnectKey(ctx context.Context) (string, error) {
	key := "tb_pc_" + rand.Text()
	return key, changed(s.db.ExecContext(ctx, `UPDATE users SET connect_key = ? WHERE id = ?`, hash(key), s.user))
}

func (s *Store) ForgetConnectKey(ctx context.Context) error {
	return changed(s.db.ExecContext(ctx, `UPDATE users SET connect_key = NULL WHERE id = ?`, s.user))
}

func (s *Store) UserByConnectKey(ctx context.Context, key string) (User, error) {
	return s.findUser(ctx, `connect_key = ?`, hash(key))
}

const (
	modelKey        = "anthropic"
	modelBaseURLKey = "model_base_url"
)

func AgentKey(projectID string) string { return "agent:" + projectID }

func (s *Store) SetModel(ctx context.Context, model, key string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.setSecret(ctx, tx, modelKey, key); err != nil {
			return err
		}
		if model == "" {
			if err := s.setSecret(ctx, tx, modelBaseURLKey, ""); err != nil {
				return err
			}
		}
		return changed(tx.ExecContext(ctx, `UPDATE users SET model = ? WHERE id = ?`, model, s.user))
	})
}

func (s *Store) SetModelBaseURL(ctx context.Context, baseURL string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		return s.setSecret(ctx, tx, modelBaseURLKey, strings.TrimSpace(baseURL))
	})
}

func (s *Store) ModelBaseURL(ctx context.Context) (string, error) {
	return s.Secret(ctx, modelBaseURLKey)
}

func (s *Store) SetAgentKey(ctx context.Context, projectID, key string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := s.project(ctx, tx, projectID); err != nil {
			return err
		}
		return s.setSecret(ctx, tx, AgentKey(projectID), key)
	})
}

func (s *Store) ModelKey(ctx context.Context) (string, error) { return s.Secret(ctx, modelKey) }

func (s *Store) DeleteUser(ctx context.Context) error {
	if strings.HasPrefix(s.user, TeamPrefix) || s.user == "" {
		return ErrForbidden
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := leaveTeams(ctx, tx, s.user); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM toolsets WHERE project_id IN (SELECT id FROM projects WHERE user_id = ?)`,
			`DELETE FROM prompts WHERE project_id IN (SELECT id FROM projects WHERE user_id = ?)`,
			`DELETE FROM traces WHERE user_id = ?`,
			`DELETE FROM projects WHERE user_id = ?`,
			`DELETE FROM secrets WHERE user_id = ?`,
			`DELETE FROM shares WHERE owner_id = ?`,
			`DELETE FROM api_tokens WHERE owner_id = ?`,
			`DELETE FROM users WHERE id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, s.user); err != nil {
				return err
			}
		}
		return nil
	})
}

func newCipher(path, secretKey string) (cipher.AEAD, error) {
	if secretKey == "" {
		file := path + ".key"
		data, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			data = []byte(rand.Text())
			err = os.WriteFile(file, data, 0o600)
		} else if err == nil {
			_ = os.Chmod(file, 0o600)
		}
		if err != nil {
			return nil, fmt.Errorf("can't use the key file: %w", err)
		}
		if secretKey = strings.TrimSpace(string(data)); secretKey == "" {
			return nil, fmt.Errorf("%s is empty: delete it to create another", file)
		}
	}
	block, err := aes.NewCipher(hash(secretKey))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *Store) context(name string) []byte {
	return []byte(hex.EncodeToString([]byte(s.user)) + "/" + name)
}

func (s *Store) setSecret(ctx context.Context, tx *sql.Tx, name, value string) error {
	if value == "" {
		_, err := tx.ExecContext(ctx, `DELETE FROM secrets WHERE user_id = ? AND name = ?`, s.user, name)
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO secrets (user_id, name, value) VALUES (?, ?, ?)
		ON CONFLICT(user_id, name) DO UPDATE SET value = excluded.value`, s.user, name, s.aead.Seal(nil, nil, []byte(value), s.context(name)))
	return err
}

func (s *Store) Secret(ctx context.Context, name string) (string, error) {
	var sealed []byte
	err := s.reads.QueryRowContext(ctx, `SELECT value FROM secrets WHERE user_id = ? AND name = ?`, s.user, name).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	plain, err := s.aead.Open(nil, nil, sealed, s.context(name))
	if err != nil {
		return "", ErrSecret
	}
	return string(plain), nil
}

func (s *Store) HasSecret(ctx context.Context, name string) (has bool, err error) {
	err = s.reads.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM secrets WHERE user_id = ? AND name = ?)`, s.user, name).Scan(&has)
	return has, err
}
