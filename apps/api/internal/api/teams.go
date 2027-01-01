package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/store"
)

const teamCookie = "tracebench_team"

type teamKey struct{}

func teamOf(r *http.Request) *store.Team {
	t, _ := r.Context().Value(teamKey{}).(*store.Team)
	return t
}

func withTeam(r *http.Request, t *store.Team) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), teamKey{}, t))
}

func (s *Server) ownerID(r *http.Request) string {
	if t := teamOf(r); t != nil {
		return store.TeamOwnerID(t.ID)
	}
	return userOf(r).ID
}

func withOwner(r *http.Request, ownerID string) *http.Request {
	if teamID, isTeam := strings.CutPrefix(ownerID, store.TeamPrefix); isTeam {
		return withTeam(r, &store.Team{ID: teamID})
	}
	return withUser(r, store.User{ID: ownerID})
}

func requestedTeamID(r *http.Request) string {
	if h := strings.TrimSpace(r.Header.Get("X-Tracebench-Team")); h != "" {
		return h
	}
	if c, err := r.Cookie(teamCookie); err == nil {
		return strings.TrimSpace(c.Value)
	}
	return ""
}

func (s *Server) resolveActiveTeam(r *http.Request, userID string) *store.Team {
	id := requestedTeamID(r)
	if id == "" || userID == "" {
		return nil
	}
	t, err := s.store.TeamSummaryForMember(r.Context(), id, userID)
	if err != nil {
		return nil
	}
	return &t
}

func (s *Server) teams(r *http.Request) (any, error) {
	list, err := s.store.Teams(r.Context(), userOf(r).ID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"teams": list}
	if active := teamOf(r); active != nil {
		out["activeTeamId"] = active.ID
	}
	return out, nil
}

func (s *Server) createTeam(w http.ResponseWriter, r *http.Request) {
	handle(func(r *http.Request) (any, error) {
		var in struct{ Name string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		team, err := s.store.CreateTeam(r.Context(), in.Name, userOf(r))
		if err != nil {
			return nil, httpError{http.StatusBadRequest, err.Error()}
		}
		setCookie(w, r, teamCookie, team.ID, 30*24*time.Hour)
		return team, nil
	})(w, r)
}

func (s *Server) switchTeam(w http.ResponseWriter, r *http.Request) {
	handle(func(r *http.Request) (any, error) {
		var in struct{ TeamID string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		id := strings.TrimSpace(in.TeamID)
		if id == "" {
			setCookie(w, r, teamCookie, "", 0)
			return map[string]any{"ok": true, "teamId": ""}, nil
		}
		if _, err := s.store.TeamForMember(r.Context(), id, userOf(r).ID); err != nil {
			return nil, err
		}
		setCookie(w, r, teamCookie, id, 30*24*time.Hour)
		return map[string]any{"ok": true, "teamId": id}, nil
	})(w, r)
}

func (s *Server) createTeamInvite(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	token, err := s.store.NewTeamInvite(r.Context(), r.PathValue("id"), userOf(r).ID)
	if err != nil {
		return nil, err
	}
	return map[string]string{"token": token, "url": "/join/" + token}, nil
}

func (s *Server) joinTeam(w http.ResponseWriter, r *http.Request) {
	handle(func(r *http.Request) (any, error) {
		var in struct{ Token string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		team, err := s.store.JoinTeam(r.Context(), strings.TrimSpace(in.Token), userOf(r))
		if err != nil {
			return nil, err
		}
		setCookie(w, r, teamCookie, team.ID, 30*24*time.Hour)
		return team, nil
	})(w, r)
}

func (s *Server) removeTeamMember(w http.ResponseWriter, r *http.Request) {
	handle(func(r *http.Request) (any, error) {
		if err := decode(r, &struct{}{}); err != nil {
			return nil, err
		}
		teamID, targetID := r.PathValue("id"), r.PathValue("userId")
		actor := userOf(r).ID
		if err := s.store.RemoveTeamMember(r.Context(), teamID, actor, targetID); err != nil {
			return nil, err
		}
		if targetID == actor && requestedTeamID(r) == teamID {
			setCookie(w, r, teamCookie, "", 0)
		}
		return map[string]bool{"ok": true}, nil
	})(w, r)
}

func (s *Server) deleteTeam(w http.ResponseWriter, r *http.Request) {
	handle(func(r *http.Request) (any, error) {
		if err := decode(r, &struct{}{}); err != nil {
			return nil, err
		}
		teamID := r.PathValue("id")
		t, err := s.store.TeamSummaryForMember(r.Context(), teamID, userOf(r).ID)
		if err != nil {
			return nil, err
		}
		if t.Role != store.RoleOwner {
			return nil, store.ErrForbidden
		}
		ownerNS := store.TeamOwnerID(teamID)
		if err := s.stopJobs(r.Context(), errStopped, func(j *job) bool { return j.user == ownerNS }); err != nil {
			return nil, err
		}
		if err := s.store.DeleteTeam(r.Context(), teamID, userOf(r).ID); err != nil {
			return nil, err
		}
		if requestedTeamID(r) == teamID {
			setCookie(w, r, teamCookie, "", 0)
		}
		return map[string]bool{"ok": true}, nil
	})(w, r)
}

func (s *Server) setTeamModel(r *http.Request) (any, error) {
	var in struct {
		Model   string `json:"model"`
		Key     string `json:"key"`
		BaseURL string `json:"baseUrl"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	teamID := r.PathValue("id")
	t, err := s.store.TeamForMember(r.Context(), teamID, userOf(r).ID)
	if err != nil {
		return nil, err
	}
	if t.Role != store.RoleOwner {
		return nil, store.ErrForbidden
	}
	in.Model = strings.TrimSpace(in.Model)
	teamStore := s.store.As(store.TeamOwnerID(teamID))
	if in.Model == "" {
		_ = teamStore.SetModelBaseURL(r.Context(), "")
		return map[string]bool{"ok": true}, s.store.SetTeamModel(r.Context(), teamID, "", "")
	}
	if !agent.IsAPIModel(in.Model) {
		return nil, httpError{http.StatusBadRequest, "there is no such model"}
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		key, err = teamStore.ModelKey(r.Context())
		if err != nil {
			return nil, err
		}
	}
	baseURL := strings.TrimSpace(in.BaseURL)
	if key == "" && baseURL == "" {
		return nil, httpError{http.StatusBadRequest, "add your API key"}
	}
	if err := s.spend(r, "runs", 1, runsPerHour); err != nil {
		return nil, err
	}
	if err := agent.CheckModelKey(r.Context(), in.Model, key, baseURL); err != nil {
		return nil, httpError{http.StatusUnprocessableEntity, err.Error()}
	}
	if err := s.store.SetTeamModel(r.Context(), teamID, in.Model, key); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, teamStore.SetModelBaseURL(r.Context(), baseURL)
}

func (s *Server) newTeamTraceKey(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	teamID := r.PathValue("id")
	t, err := s.store.TeamForMember(r.Context(), teamID, userOf(r).ID)
	if err != nil {
		return nil, err
	}
	if t.Role != store.RoleOwner {
		return nil, store.ErrForbidden
	}
	key, err := s.store.NewTeamTraceKey(r.Context(), teamID)
	return map[string]string{"key": key}, err
}

func (s *Server) tokens(r *http.Request) (any, error) {
	return s.data(r).APITokens(r.Context())
}

func (s *Server) createToken(r *http.Request) (any, error) {
	var in struct{ Name string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if t := teamOf(r); t != nil && t.Role != store.RoleOwner {
		return nil, store.ErrForbidden
	}
	tok, raw, err := s.data(r).CreateAPIToken(r.Context(), in.Name, userOf(r).Login)
	if err != nil {
		return nil, httpError{http.StatusBadRequest, err.Error()}
	}
	return map[string]any{"token": tok, "secret": raw}, nil
}

func (s *Server) deleteToken(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	if t := teamOf(r); t != nil && t.Role != store.RoleOwner {
		return nil, store.ErrForbidden
	}
	if err := s.data(r).DeleteAPIToken(r.Context(), r.PathValue("id")); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

func teamError(err error) (int, bool) {
	switch {
	case errors.Is(err, store.ErrForbidden):
		return http.StatusForbidden, true
	case errors.Is(err, store.ErrInviteExpired):
		return http.StatusGone, true
	case errors.Is(err, store.ErrLastOwner):
		return http.StatusConflict, true
	}
	return 0, false
}

func (s *Server) namespaceFromBearer(ctx context.Context, r *http.Request) (string, error) {
	raw, hasBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	raw = strings.TrimSpace(raw)
	if hasBearer && raw != "" {
		owner, err := s.store.OwnerByAPIToken(ctx, raw)
		if errors.Is(err, store.ErrNotFound) {
			return "", httpError{http.StatusUnauthorized, "invalid CI token: create one in Team / Tokens"}
		}
		return owner, err
	}
	if s.github != nil {
		return "", httpError{http.StatusUnauthorized, "send your CI token: Authorization: Bearer <token>"}
	}
	return "", nil
}
