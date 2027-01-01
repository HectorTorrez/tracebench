package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	TeamPrefix = "team:"

	RoleOwner  = "owner"
	RoleMember = "member"

	inviteLife = 7 * 24 * time.Hour
)

var (
	ErrForbidden     = errors.New("you don't have permission for this team action")
	ErrInviteExpired = errors.New("this invite link is invalid or has expired")
	ErrLastOwner     = errors.New("a team must keep at least one owner")
	reTeamSlug       = regexp.MustCompile(`[^a-z0-9]+`)
)

type Team struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Slug      string       `json:"slug"`
	Role      string       `json:"role"`
	Model     string       `json:"model,omitempty"`
	BaseURL   string       `json:"baseUrl,omitempty"`
	CreatedAt int64        `json:"createdAt"`
	Members   []TeamMember `json:"members,omitempty"`
}

type TeamMember struct {
	UserID   string `json:"userId"`
	Login    string `json:"login"`
	Role     string `json:"role"`
	JoinedAt int64  `json:"joinedAt"`
}

func TeamOwnerID(teamID string) string { return TeamPrefix + teamID }

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func slugify(name string) string {
	s := reTeamSlug.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	s = strings.Trim(s, "-")
	if s == "" {
		s = "team"
	}
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "-")
	}
	return s + "-" + randomHex(2)
}

func (s *Store) CreateTeam(ctx context.Context, name string, creator User) (Team, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Team{}, errors.New("the team needs a name")
	}
	if len([]rune(name)) > 80 {
		return Team{}, errors.New("the team name is too long")
	}
	now := time.Now().UnixMilli()
	team := Team{
		ID:        randomHex(5),
		Name:      name,
		Slug:      slugify(name),
		Role:      RoleOwner,
		CreatedAt: now,
		Members: []TeamMember{{
			UserID:   creator.ID,
			Login:    creator.Login,
			Role:     RoleOwner,
			JoinedAt: now,
		}},
	}
	err := s.As("").tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO teams (id, name, slug, created_at, created_by) VALUES (?, ?, ?, ?, ?)`,
			team.ID, team.Name, team.Slug, team.CreatedAt, creator.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, login, role, joined_at) VALUES (?, ?, ?, ?, ?)`,
			team.ID, creator.ID, creator.Login, RoleOwner, now)
		return err
	})
	return team, err
}

func (s *Store) Teams(ctx context.Context, userID string) ([]Team, error) {
	rows, err := s.reads.QueryContext(ctx, `SELECT t.id, t.name, t.slug, t.model, t.created_at, m.role
		FROM teams t JOIN team_members m ON m.team_id = t.id
		WHERE m.user_id = ? ORDER BY t.created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Team{}
	index := map[string]int{}
	args := []any{}
	marks := []string{}
	for rows.Next() {
		var t Team
		if err := rows.Scan(&t.ID, &t.Name, &t.Slug, &t.Model, &t.CreatedAt, &t.Role); err != nil {
			return nil, err
		}
		t.Members = []TeamMember{}
		index[t.ID] = len(out)
		args = append(args, t.ID)
		marks = append(marks, "?")
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	mRows, err := s.reads.QueryContext(ctx, `SELECT team_id, user_id, login, role, joined_at FROM team_members WHERE team_id IN (`+strings.Join(marks, ",")+`) ORDER BY joined_at`, args...)
	if err != nil {
		return nil, err
	}
	defer mRows.Close()
	for mRows.Next() {
		var teamID string
		var m TeamMember
		if err := mRows.Scan(&teamID, &m.UserID, &m.Login, &m.Role, &m.JoinedAt); err != nil {
			return nil, err
		}
		if idx, ok := index[teamID]; ok {
			out[idx].Members = append(out[idx].Members, m)
		}
	}
	if err := mRows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if baseURL, err := s.As(TeamOwnerID(out[i].ID)).ModelBaseURL(ctx); err == nil {
			out[i].BaseURL = baseURL
		}
	}
	return out, nil
}

func (s *Store) teamMembers(ctx context.Context, teamID string) ([]TeamMember, error) {
	rows, err := s.reads.QueryContext(ctx, `SELECT user_id, login, role, joined_at FROM team_members WHERE team_id = ? ORDER BY joined_at`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TeamMember{}
	for rows.Next() {
		var m TeamMember
		if err := rows.Scan(&m.UserID, &m.Login, &m.Role, &m.JoinedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) TeamSummaryForMember(ctx context.Context, teamID, userID string) (Team, error) {
	var t Team
	err := s.reads.QueryRowContext(ctx, `SELECT t.id, t.name, t.slug, t.model, t.created_at, m.role
		FROM teams t JOIN team_members m ON m.team_id = t.id
		WHERE t.id = ? AND m.user_id = ?`, teamID, userID).Scan(&t.ID, &t.Name, &t.Slug, &t.Model, &t.CreatedAt, &t.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	if err != nil {
		return Team{}, err
	}
	if baseURL, berr := s.As(TeamOwnerID(t.ID)).ModelBaseURL(ctx); berr == nil {
		t.BaseURL = baseURL
	}
	return t, nil
}

func (s *Store) TeamForMember(ctx context.Context, teamID, userID string) (Team, error) {
	t, err := s.TeamSummaryForMember(ctx, teamID, userID)
	if err != nil {
		return Team{}, err
	}
	t.Members, err = s.teamMembers(ctx, t.ID)
	return t, err
}

func (s *Store) NewTeamInvite(ctx context.Context, teamID, actorID string) (string, error) {
	t, err := s.TeamForMember(ctx, teamID, actorID)
	if err != nil {
		return "", err
	}
	if t.Role != RoleOwner {
		return "", ErrForbidden
	}
	token := "inv_" + rand.Text()
	now := time.Now()
	err = s.As("").tx(ctx, func(tx *sql.Tx) error {
		_, _ = tx.ExecContext(ctx, `DELETE FROM team_invites WHERE expires_at < ?`, now.UnixMilli())
		_, err := tx.ExecContext(ctx, `INSERT INTO team_invites (token, team_id, created_by, expires_at) VALUES (?, ?, ?, ?)`,
			hash(token), teamID, actorID, now.Add(inviteLife).UnixMilli())
		return err
	})
	return token, err
}

func (s *Store) JoinTeam(ctx context.Context, token string, u User) (Team, error) {
	now := time.Now().UnixMilli()
	var teamID string
	err := s.As("").tx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT team_id FROM team_invites WHERE token = ? AND expires_at > ?`, hash(token), now).Scan(&teamID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrInviteExpired
			}
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, login, role, joined_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(team_id, user_id) DO UPDATE SET login = excluded.login`,
			teamID, u.ID, u.Login, RoleMember, now)
		return err
	})
	if err != nil {
		return Team{}, err
	}
	return s.TeamForMember(ctx, teamID, u.ID)
}

func (s *Store) RemoveTeamMember(ctx context.Context, teamID, actorID, targetID string) error {
	t, err := s.TeamForMember(ctx, teamID, actorID)
	if err != nil {
		return err
	}
	if actorID != targetID && t.Role != RoleOwner {
		return ErrForbidden
	}
	return s.As("").tx(ctx, func(tx *sql.Tx) error {
		var targetRole string
		if err := tx.QueryRowContext(ctx, `SELECT role FROM team_members WHERE team_id = ? AND user_id = ?`, teamID, targetID).Scan(&targetRole); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if targetRole == RoleOwner {
			var owners int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_members WHERE team_id = ? AND role = ?`, teamID, RoleOwner).Scan(&owners); err != nil {
				return err
			}
			if owners <= 1 {
				return ErrLastOwner
			}
		}
		return changed(tx.ExecContext(ctx, `DELETE FROM team_members WHERE team_id = ? AND user_id = ?`, teamID, targetID))
	})
}

func (s *Store) DeleteTeam(ctx context.Context, teamID, actorID string) error {
	t, err := s.TeamForMember(ctx, teamID, actorID)
	if err != nil {
		return err
	}
	if t.Role != RoleOwner {
		return ErrForbidden
	}
	return s.As("").tx(ctx, func(tx *sql.Tx) error { return deleteTeam(ctx, tx, teamID) })
}

func deleteTeam(ctx context.Context, tx *sql.Tx, teamID string) error {
	for _, q := range []string{
		`DELETE FROM toolsets WHERE project_id IN (SELECT id FROM projects WHERE user_id = ?)`,
		`DELETE FROM prompts WHERE project_id IN (SELECT id FROM projects WHERE user_id = ?)`,
		`DELETE FROM traces WHERE user_id = ?`,
		`DELETE FROM projects WHERE user_id = ?`,
		`DELETE FROM secrets WHERE user_id = ?`,
		`DELETE FROM shares WHERE owner_id = ?`,
		`DELETE FROM api_tokens WHERE owner_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, TeamOwnerID(teamID)); err != nil {
			return err
		}
	}
	return changed(tx.ExecContext(ctx, `DELETE FROM teams WHERE id = ?`, teamID))
}

func leaveTeams(ctx context.Context, tx *sql.Tx, userID string) error {
	rows, err := tx.QueryContext(ctx, `SELECT team_id FROM team_members WHERE user_id = ?`, userID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var teams []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		teams = append(teams, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM team_members WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, id := range teams {
		var people, owners int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(role = ?), 0) FROM team_members WHERE team_id = ?`, RoleOwner, id).Scan(&people, &owners); err != nil {
			return err
		}
		if people == 0 {
			if err := deleteTeam(ctx, tx, id); err != nil {
				return err
			}
		} else if owners == 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE team_members SET role = ?1 WHERE team_id = ?2 AND user_id =
				(SELECT user_id FROM team_members WHERE team_id = ?2 ORDER BY joined_at, user_id LIMIT 1)`, RoleOwner, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) SetTeamModel(ctx context.Context, teamID, model, key string) error {
	teamStore := s.As(TeamOwnerID(teamID))
	return teamStore.tx(ctx, func(tx *sql.Tx) error {
		if err := teamStore.setSecret(ctx, tx, modelKey, key); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, `UPDATE teams SET model = ? WHERE id = ?`, model, teamID))
	})
}

func (s *Store) NewTeamTraceKey(ctx context.Context, teamID string) (string, error) {
	key := "tb_" + rand.Text()
	return key, changed(s.db.ExecContext(ctx, `UPDATE teams SET trace_key = ? WHERE id = ?`, hash(key), teamID))
}

func (s *Store) OwnerByTraceKey(ctx context.Context, key string) (ownerID string, err error) {
	u, err := s.UserByTraceKey(ctx, key)
	if err == nil {
		return u.ID, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	var teamID string
	err = s.reads.QueryRowContext(ctx, `SELECT id FROM teams WHERE trace_key = ?`, hash(key)).Scan(&teamID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return TeamOwnerID(teamID), nil
}
