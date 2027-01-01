package api

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

func TestDeleteTeamChecksOwnerBeforeStoppingJobs(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(filepath.Join(t.TempDir(), "sec.db"), strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewPublic(st, GitHub{ClientID: "id", ClientSecret: "sec"}, fstest.MapFS{"index.html": {Data: []byte("ok")}}, project.English)
	h := srv.Handler()

	aliceTok, err := st.SignIn(ctx, "gh:1", "alice")
	if err != nil {
		t.Fatal(err)
	}
	bobTok, err := st.SignIn(ctx, "gh:2", "bob")
	if err != nil {
		t.Fatal(err)
	}
	aliceCookie := &http.Cookie{Name: sessionCookie, Value: aliceTok}
	bobCookie := &http.Cookie{Name: sessionCookie, Value: bobTok}

	w := apiReq(t, h, "POST", "/api/teams", map[string]string{"name": "Alpha"}, nil, aliceCookie)
	if w.Code != 200 {
		t.Fatalf("create team: %d %s", w.Code, w.Body.String())
	}
	var team store.Team
	if err := json.Unmarshal(w.Body.Bytes(), &team); err != nil {
		t.Fatal(err)
	}

	jobCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	j := &job{
		user:    store.TeamOwnerID(team.ID),
		project: "proj1",
		run:     true,
		cancel:  cancel,
		done:    make(chan struct{}),
	}
	srv.jobs.mu.Lock()
	srv.jobs.all = map[*job]struct{}{j: {}}
	srv.jobs.mu.Unlock()
	defer close(j.done)

	w = apiReq(t, h, "DELETE", "/api/teams/"+team.ID, map[string]any{}, nil, bobCookie)
	if w.Code != http.StatusNotFound && w.Code != http.StatusForbidden {
		t.Fatalf("bob delete team: got %d", w.Code)
	}
	if jobCtx.Err() != nil {
		t.Fatalf("unauthorized deleteTeam cancelled active team job: %v", context.Cause(jobCtx))
	}
}

func TestPublishCIValidatesURLAndAuthBeforeBody(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(filepath.Join(t.TempDir(), "pub.db"), strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewPublic(st, GitHub{ClientID: "id", ClientSecret: "sec"}, fstest.MapFS{"index.html": {Data: []byte("ok")}}, project.English)
	h := srv.Handler()

	w := apiReq(t, h, "POST", "/api/ci/publish", map[string]any{}, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: got %d, want 401", w.Code)
	}

	if _, err := st.SignIn(ctx, "gh:1", "alice"); err != nil {
		t.Fatal(err)
	}
	_, rawTok, err := st.As("gh:1").CreateAPIToken(ctx, "ci", "alice")
	if err != nil {
		t.Fatal(err)
	}

	badPayload := map[string]any{
		"project": map[string]any{
			"name":   "Demo",
			"prompt": "Be helpful",
			"cases":  []map[string]any{{"id": "c1", "name": "One", "message": "hi"}},
		},
		"traces": []*trace.Trace{{ID: "t1", CaseID: "c1", Name: "One"}},
		"meta":   map[string]any{"ciUrl": "javascript:alert(1)"},
	}
	w = apiReq(t, h, "POST", "/api/ci/publish", badPayload, map[string]string{"Authorization": "Bearer " + rawTok})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("javascript ciUrl: got %d %s, want 400", w.Code, w.Body.String())
	}
}

func TestCSRFProtectionBlocksCrossSitePost(t *testing.T) {
	h := newServer(t)
	w := apiReq(t, h, "POST", "/api/projects", map[string]any{"name": "X"}, map[string]string{
		"Sec-Fetch-Site": "cross-site",
		"Origin":         "https://evil.example",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST: got %d, want 403", w.Code)
	}
}

func TestConnectedComputerAliveConflictAndTurnRoundtrip(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(filepath.Join(t.TempDir(), "pc.db"), strings.Repeat("c", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewPublic(st, GitHub{ClientID: "id", ClientSecret: "sec"}, fstest.MapFS{"index.html": {Data: []byte("ok")}}, project.English)
	defer srv.Disconnect()
	h := srv.Handler()

	if _, err := st.SignIn(ctx, "gh:1", "alice"); err != nil {
		t.Fatal(err)
	}
	connectKey, err := st.As("gh:1").NewConnectKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	auth := map[string]string{"Authorization": "Bearer " + connectKey}
	modelName := "claude-code/" + agent.ClaudeModels()[0]

	w := apiReq(t, h, "POST", "/api/connect/alive", map[string]any{
		"computer": "pc-1",
		"name":     "Mac",
		"models":   []string{modelName},
		"first":    true,
	}, auth)
	if w.Code != 200 {
		t.Fatalf("first alive: %d %s", w.Code, w.Body.String())
	}

	w = apiReq(t, h, "POST", "/api/connect/alive", map[string]any{
		"computer": "pc-2",
		"name":     "Linux",
		"models":   []string{modelName},
		"first":    false,
	}, auth)
	if w.Code != http.StatusConflict {
		t.Fatalf("second computer without first: got %d, want 409", w.Code)
	}

	var wg sync.WaitGroup
	var gotTurn agent.Turn
	var turnErr error
	wg.Go(func() {
		m := srv.computers.model("gh:1", modelName)
		gotTurn, turnErr = m.Next(ctx, project.Setup{}, []agent.Message{{Role: "user", Content: "ping"}})
	})

	nextW := apiReq(t, h, "POST", "/api/connect/next", map[string]any{"computer": "pc-1"}, auth)
	if nextW.Code != 200 {
		t.Fatalf("connectNext: %d %s", nextW.Code, nextW.Body.String())
	}
	var nextResp struct {
		Turn *agent.TurnRequest `json:"turn"`
	}
	if err := json.Unmarshal(nextW.Body.Bytes(), &nextResp); err != nil || nextResp.Turn == nil {
		t.Fatalf("expected turn, got %s (%v)", nextW.Body.String(), err)
	}

	ansW := apiReq(t, h, "POST", "/api/connect/answer", map[string]any{
		"computer": "pc-1",
		"answer":   agent.TurnAnswer{ID: nextResp.Turn.ID, Turn: agent.Turn{Reply: "pong"}},
	}, auth)
	if ansW.Code != 200 {
		t.Fatalf("connectAnswer: %d %s", ansW.Code, ansW.Body.String())
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for planModel.Next")
	}
	if turnErr != nil || gotTurn.Reply != "pong" {
		t.Fatalf("got turn=%+v err=%v", gotTurn, turnErr)
	}
}
