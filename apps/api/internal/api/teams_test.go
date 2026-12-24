package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

func apiReq(t *testing.T, h http.Handler, method, path string, body any, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, "https://tb.example"+path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestTeamsInvitesSharesAndCIPublish(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(filepath.Join(t.TempDir(), "team.db"), strings.Repeat("a", 64))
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

	// Alice creates a shared team workspace.
	res := apiReq(t, h, "POST", "/api/teams", map[string]string{"name": "Platform AI"}, nil, aliceCookie)
	if res.Code != http.StatusOK {
		t.Fatalf("create team failed: %d %s", res.Code, res.Body.String())
	}
	var team store.Team
	if err := json.Unmarshal(res.Body.Bytes(), &team); err != nil {
		t.Fatal(err)
	}
	teamHeader := map[string]string{"X-Tracebench-Team": team.ID}

	// Alice generates an invite link and Bob joins.
	res = apiReq(t, h, "POST", "/api/teams/"+team.ID+"/invites", struct{}{}, nil, aliceCookie)
	if res.Code != http.StatusOK {
		t.Fatalf("create invite failed: %d %s", res.Code, res.Body.String())
	}
	var inv struct{ Token, URL string }
	_ = json.Unmarshal(res.Body.Bytes(), &inv)
	if !strings.HasPrefix(inv.URL, "/join/") {
		t.Fatalf("unexpected invite url: %+v", inv)
	}

	res = apiReq(t, h, "POST", "/api/teams/join", map[string]string{"token": inv.Token}, nil, bobCookie)
	if res.Code != http.StatusOK {
		t.Fatalf("bob join failed: %d %s", res.Code, res.Body.String())
	}

	// Bob (member) cannot create invites or delete the team.
	if res = apiReq(t, h, "POST", "/api/teams/"+team.ID+"/invites", struct{}{}, nil, bobCookie); res.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member invite, got %d", res.Code)
	}
	if res = apiReq(t, h, "DELETE", "/api/teams/"+team.ID, struct{}{}, nil, bobCookie); res.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member delete, got %d", res.Code)
	}
	// Alice (sole owner) cannot leave without deleting the team.
	if res = apiReq(t, h, "DELETE", "/api/teams/"+team.ID+"/members/gh:1", struct{}{}, nil, aliceCookie); res.Code != http.StatusConflict {
		t.Fatalf("expected 409 for last owner leave, got %d %s", res.Code, res.Body.String())
	}

	// Alice creates a team-scoped CI publish token.
	res = apiReq(t, h, "POST", "/api/tokens", map[string]string{"name": "GitHub Actions"}, teamHeader, aliceCookie)
	if res.Code != http.StatusOK {
		t.Fatalf("create token failed: %d %s", res.Code, res.Body.String())
	}
	var tokResp struct {
		Token  store.APIToken `json:"token"`
		Secret string         `json:"secret"`
	}
	_ = json.Unmarshal(res.Body.Bytes(), &tokResp)
	if !strings.HasPrefix(tokResp.Secret, "tb_ci_") {
		t.Fatalf("unexpected CI token: %q", tokResp.Secret)
	}

	// CI publishes a run with metadata and createShare=true into the team workspace.
	pubBody := publishRequest{
		Project: project.Project{
			Name:   "Support Bot",
			Prompt: "Always be polite.",
			Cases: []project.Case{
				{ID: "c1", Title: "Greeting", Message: "Hi", Checks: []project.Check{{Kind: project.Replies}}},
			},
		},
		Prompt: "Always be polite.",
		Traces: []*trace.Trace{
			{
				CaseID: "c1",
				Name:   "Greeting",
				Model:  "claude-sonnet-5-6",
				Status: "ok",
				Spans:  []trace.Span{{ID: "s1", Name: "agent", Kind: trace.KindAgent, Status: "ok", Input: "Hi", Output: "Hello!"}},
				Checks: []trace.Check{{Label: "Replies", Pass: true, Got: "replied"}},
			},
		},
		Meta:        &store.RunMeta{Branch: "feat/prompt-v2", Commit: "abcdef12", PR: "42", Author: "alice", Source: "ci"},
		CreateShare: true,
	}
	// Unauthenticated publish must fail in accounts mode.
	if res = apiReq(t, h, "POST", "/api/ci/publish", pubBody, nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", res.Code)
	}
	res = apiReq(t, h, "POST", "/api/ci/publish", pubBody, map[string]string{"Authorization": "Bearer " + tokResp.Secret})
	if res.Code != http.StatusOK {
		t.Fatalf("ci publish failed: %d %s", res.Code, res.Body.String())
	}
	var pubOut struct {
		ProjectID  string `json:"projectId"`
		ShareToken string `json:"shareToken"`
		Passed     int    `json:"passed"`
	}
	_ = json.Unmarshal(res.Body.Bytes(), &pubOut)
	if pubOut.Passed != 1 || pubOut.ShareToken == "" {
		t.Fatalf("unexpected publish output: %+v", pubOut)
	}

	// Bob sees the team project when using the team workspace, but NOT in his personal workspace.
	res = apiReq(t, h, "GET", "/api/projects", nil, teamHeader, bobCookie)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Support Bot") {
		t.Fatalf("bob should see team project: %d %s", res.Code, res.Body.String())
	}
	res = apiReq(t, h, "GET", "/api/projects", nil, nil, bobCookie)
	if res.Code != http.StatusOK || strings.Contains(res.Body.String(), "Support Bot") {
		t.Fatalf("bob's personal workspace must stay isolated: %d %s", res.Code, res.Body.String())
	}

	// Public visitor (no cookies!) can view the shared version report and its runs.
	res = apiReq(t, h, "GET", "/api/share/"+pubOut.ShareToken, nil, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("public share failed: %d %s", res.Code, res.Body.String())
	}
	var sharedVer struct {
		Kind        string  `json:"kind"`
		ProjectName string  `json:"projectName"`
		Version     version `json:"version"`
	}
	_ = json.Unmarshal(res.Body.Bytes(), &sharedVer)
	runID := sharedVer.Version.Results["c1"].ID
	if sharedVer.Kind != store.ShareVersion || sharedVer.ProjectName != "Support Bot" || runID == "" {
		t.Fatalf("unexpected shared version payload: %+v", sharedVer)
	}
	sharedRun := "/api/share/" + pubOut.ShareToken + "/traces/" + runID
	if tres := apiReq(t, h, "GET", sharedRun, nil, nil); tres.Code != http.StatusOK || !strings.Contains(tres.Body.String(), `"kind":"trace"`) {
		t.Fatalf("public run failed: %d %s", tres.Code, tres.Body.String())
	}
	var links []store.SharedItem
	res = apiReq(t, h, "GET", "/api/shares", nil, teamHeader, aliceCookie)
	if _ = json.Unmarshal(res.Body.Bytes(), &links); len(links) != 1 || links[0].Name != "Support Bot" || links[0].Version != 1 {
		t.Fatalf("the only link should be the one that was made: %s", res.Body.String())
	}

	// A run of a case that the project doesn't have would never show up.
	bad := pubBody
	bad.Traces = []*trace.Trace{{CaseID: "other"}}
	if res = apiReq(t, h, "POST", "/api/ci/publish", bad, map[string]string{"Authorization": "Bearer " + tokResp.Secret}); res.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an unknown case, got %d", res.Code)
	}
	bad = pubBody
	bad.Project.AgentURL = "http://10.0.0.1"
	if res = apiReq(t, h, "POST", "/api/ci/publish", bad, map[string]string{"Authorization": "Bearer " + tokResp.Secret}); res.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an insecure agent, got %d", res.Code)
	}

	// Revoking the share link hides it from public access.
	if res = apiReq(t, h, "DELETE", "/api/shares/"+pubOut.ShareToken, struct{}{}, teamHeader, aliceCookie); res.Code != http.StatusOK {
		t.Fatalf("delete share failed: %d %s", res.Code, res.Body.String())
	}
	if res = apiReq(t, h, "GET", "/api/share/"+pubOut.ShareToken, nil, nil); res.Code != http.StatusNotFound {
		t.Fatalf("revoked share must 404, got %d", res.Code)
	}
	if res = apiReq(t, h, "GET", sharedRun, nil, nil); res.Code != http.StatusNotFound {
		t.Fatalf("the runs of a revoked version must 404 too, got %d", res.Code)
	}

	// With the team active, the account page is still about the person.
	if res = apiReq(t, h, "POST", "/api/account/trace-key", struct{}{}, teamHeader, bobCookie); res.Code != http.StatusOK {
		t.Fatalf("a personal trace key with a team active: %d %s", res.Code, res.Body.String())
	}
	if res = apiReq(t, h, "DELETE", "/api/account", struct{}{}, teamHeader, bobCookie); res.Code != http.StatusOK {
		t.Fatalf("bob deletes his account: %d %s", res.Code, res.Body.String())
	}
	res = apiReq(t, h, "GET", "/api/projects", nil, teamHeader, aliceCookie)
	if !strings.Contains(res.Body.String(), "Support Bot") {
		t.Fatalf("a member who leaves must not take the team's data along: %s", res.Body.String())
	}
	if res = apiReq(t, h, "GET", "/api/projects", nil, nil, bobCookie); res.Code != http.StatusUnauthorized {
		t.Fatalf("bob's session should be over, got %d", res.Code)
	}
}

func TestDeletingAnAccountLeavesItsTeamsInOrder(t *testing.T) {
	_, signIn, st := publicServerWith(t)
	ana, eva := signIn("1"), signIn("2")
	var shared, alone store.Team
	ana.do("POST", "/api/teams", `{"name":"Shared"}`, 200, &shared)
	var invite struct{ Token string }
	ana.do("POST", "/api/teams/"+shared.ID+"/invites", `{}`, 200, &invite)
	eva.do("POST", "/api/teams/join", `{"token":"`+invite.Token+`"}`, 200, nil)
	ana.do("POST", "/api/teams", `{"name":"Alone"}`, 200, &alone)
	ana.do("POST", "/api/projects", `{"name":"Secret plan"}`, 200, nil)
	ana.do("DELETE", "/api/account", `{}`, 200, nil)
	teams, err := st.Teams(t.Context(), "gh:2")
	if err != nil || len(teams) != 1 || teams[0].Role != store.RoleOwner || len(teams[0].Members) != 1 {
		t.Fatalf("eva should own the team now: %+v, %v", teams, err)
	}
	if left, err := st.As(store.TeamOwnerID(alone.ID)).Projects(t.Context()); err != nil || len(left) != 0 {
		t.Fatalf("nobody can reach these projects: %+v, %v", left, err)
	}
}
