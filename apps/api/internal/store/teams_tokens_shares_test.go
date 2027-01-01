package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

func TestTeamsTokensSharesAndAccounts(t *testing.T) {
	ctx := t.Context()
	st, err := Open(filepath.Join(t.TempDir(), "full.db"), strings.Repeat("k", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	aliceSess, err := st.SignIn(ctx, "gh:1", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if u, err := st.UserBySession(ctx, aliceSess); err != nil || u.ID != "gh:1" {
		t.Fatalf("UserBySession: got %+v %v", u, err)
	}
	if err := st.SignOut(ctx, aliceSess); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UserBySession(ctx, aliceSess); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after SignOut: got %v, want ErrNotFound", err)
	}

	alice := st.As("gh:1")
	tKey, err := alice.NewTraceKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := st.UserByTraceKey(ctx, tKey); err != nil || u.ID != "gh:1" {
		t.Fatalf("UserByTraceKey: got %+v %v", u, err)
	}
	cKey, err := alice.NewConnectKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := st.UserByConnectKey(ctx, cKey); err != nil || u.ID != "gh:1" {
		t.Fatalf("UserByConnectKey: got %+v %v", u, err)
	}
	if err := alice.ForgetConnectKey(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UserByConnectKey(ctx, cKey); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after ForgetConnectKey: got %v, want ErrNotFound", err)
	}

	if _, err := st.SignIn(ctx, "gh:2", "bob"); err != nil {
		t.Fatal(err)
	}
	team, err := st.CreateTeam(ctx, "Core", User{ID: "gh:1", Login: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := st.NewTeamInvite(ctx, team.ID, "gh:1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.JoinTeam(ctx, inv, User{ID: "gh:2", Login: "bob"}); err != nil {
		t.Fatal(err)
	}
	teams, err := st.Teams(ctx, "gh:1")
	if err != nil || len(teams) != 1 || len(teams[0].Members) != 2 {
		t.Fatalf("Teams: got %+v %v", teams, err)
	}
	summary, err := st.TeamSummaryForMember(ctx, team.ID, "gh:2")
	if err != nil || summary.Role != RoleMember {
		t.Fatalf("TeamSummaryForMember: got %+v %v", summary, err)
	}

	teamStore := st.As(TeamOwnerID(team.ID))
	tok, raw, err := teamStore.CreateAPIToken(ctx, "ci", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if owner, err := st.OwnerByAPIToken(ctx, raw); err != nil || owner != TeamOwnerID(team.ID) {
		t.Fatalf("OwnerByAPIToken: got %q %v", owner, err)
	}
	if list, err := teamStore.APITokens(ctx); err != nil || len(list) != 1 {
		t.Fatalf("APITokens: got %+v %v", list, err)
	}
	if err := teamStore.DeleteAPIToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}

	p, err := teamStore.AddProject(ctx, project.Project{ID: "p1", Name: "P1", Prompt: "Hi"})
	if err != nil {
		t.Fatal(err)
	}
	tr := &trace.Trace{
		ID:        "tr-1",
		Source:    trace.SourceOTLP,
		Name:      "run",
		CreatedAt: 1000,
		Spans:     []trace.Span{{ID: "s1", StartMs: 10, EndMs: 20}},
	}
	if _, err := teamStore.Ingest(ctx, []*trace.Trace{tr}, Limits{Traces: 10}); err != nil {
		t.Fatal(err)
	}
	found, err := teamStore.TracesByIDs(ctx, []string{teamStore.receivedID("tr-1")})
	if err != nil || len(found) != 1 {
		t.Fatalf("TracesByIDs: got %d %v", len(found), err)
	}

	sh, err := teamStore.CreateShare(ctx, ShareTrace, teamStore.receivedID("tr-1"), p.ID, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ShareByToken(ctx, sh.Token); err != nil {
		t.Fatalf("ShareByToken: %v", err)
	}
	if list, err := teamStore.Shares(ctx); err != nil || len(list) != 1 {
		t.Fatalf("Shares: got %+v %v", list, err)
	}
	if err := teamStore.DeleteShare(ctx, sh.Token); err != nil {
		t.Fatal(err)
	}

	if err := st.RemoveTeamMember(ctx, team.ID, "gh:1", "gh:2"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteTeam(ctx, team.ID, "gh:1"); err != nil {
		t.Fatal(err)
	}
}
