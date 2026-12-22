package api

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/trace"
)

// moody is a model whose answers vary: each attempt of a case takes the next letter of its
// script, p to answer as the simulated model and f to fail. Without a script it never fails.
type moody struct {
	agent.SimModel
	mu     sync.Mutex
	script map[string]string
	tried  map[string]int
}

func (*moody) Simulated() bool { return false }

func (m *moody) Next(ctx context.Context, s project.Setup, msgs []agent.Message) (agent.Turn, error) {
	if len(msgs) == 2 { // the first turn of an attempt
		m.mu.Lock()
		n, script := m.tried[s.Case.ID], m.script[s.Case.ID]
		m.tried[s.Case.ID]++
		m.mu.Unlock()
		if n < len(script) && script[n] == 'f' {
			return agent.Turn{}, agent.CaseError{Msg: "not today"}
		}
	}
	return m.SimModel.Next(ctx, s, msgs)
}

func varying(script map[string]string) *moody { return &moody{script: script, tried: map[string]int{}} }

type repeatBench struct {
	Project  project.Project
	Versions []version
}

// goodPrompt is a prompt with which the simulated model passes every test of the example.
func goodPrompt(t *testing.T) string {
	t.Helper()
	e, _ := project.FindExample(project.Refunds, project.English)
	text := e.Versions[0]
	for _, r := range agent.DescribeRules(project.Refunds, text, project.English) {
		if !r.Detected {
			text += "\n" + r.Suggest
		}
	}
	return text
}

func TestRepeatedRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	newServerAt(t, path, agent.SimModel{}) // makes the examples
	m := varying(map[string]string{"late": "ppfpf", "status": "fffff"})
	h := newServerAt(t, path, m)
	prompt := goodPrompt(t)
	do(t, h, "POST", refunds+"/versions", fmt.Sprintf(`{"text":%q,"repeats":5}`, prompt), 200, nil)

	var b repeatBench
	do(t, h, "GET", refunds, "", 200, &b)
	v := b.Versions[len(b.Versions)-1]
	if len(v.Results) != 8 || len(v.Stats) != 8 {
		t.Fatalf("got %d results and %d stats", len(v.Results), len(v.Stats))
	}
	passing := 0
	for id, s := range v.Stats {
		if s.Total != 5 || len(s.Attempts) != 5 || m.tried[id] != 5 {
			t.Errorf("%s: %d of %d, %d attempts, %d real ones", id, s.Passed, s.Total, len(s.Attempts), m.tried[id])
		}
		worth := v.Results[id]
		if worth.Passed() != (s.Passed == s.Total) {
			t.Errorf("%s: %d of %d pass, but the result says %v", id, s.Passed, s.Total, worth.Passed())
		}
		if worth.Passed() {
			passing++
		}
		// The totals are those of the stored traces, each with its number.
		var sum stats
		for i, a := range s.Attempts {
			var full trace.Trace
			do(t, h, "GET", "/api/traces/"+a.ID, "", 200, &full)
			if full.Attempt != i+1 || full.Passed() != a.Pass || (a.Failed == nil) != a.Pass {
				t.Errorf("%s: attempt %d is %+v and its trace says %d, %v", id, i+1, a, full.Attempt, full.Passed())
			}
			sum.CostUSD += full.CostUSD
			sum.TokensIn += full.TokensIn
			sum.TokensOut += full.TokensOut
			sum.DurationMs += full.DurationMs
			if !a.Pass && worth.Passed() || a.ID == worth.ID && i > 0 && s.Attempts[0].Pass == a.Pass {
				t.Errorf("%s: attempt %d isn't the one worth opening", id, i+1)
			}
		}
		if sum.CostUSD != s.CostUSD || sum.TokensIn != s.TokensIn || sum.TokensOut != s.TokensOut || sum.DurationMs != s.DurationMs {
			t.Errorf("%s: the totals are %+v, and the traces add up to %+v", id, s, sum)
		}
	}
	// Attempts start in order, but may reach the model in another.
	if s := v.Stats["late"]; s.Passed != 3 || v.Results["late"].Checks[0].Got != "not today" {
		t.Errorf("unstable: got %+v", s)
	}
	if s := v.Stats["status"]; s.Passed != 0 {
		t.Errorf("failing: got %+v", s)
	}

	// An unstable test never counts as passing.
	var list []summary
	do(t, h, "GET", "/api/projects", "", 200, &list)
	if list[0].Current != 8 || passing != 6 || list[0].Passing != 6 {
		t.Errorf("got %+v with %d passing", list[0], passing)
	}

	// Versions from before, and from now without repeats, count one attempt.
	do(t, h, "POST", refunds+"/versions", `{"text":"p"}`, 200, nil)
	do(t, h, "GET", refunds, "", 200, &b)
	for _, v := range []version{b.Versions[0], b.Versions[len(b.Versions)-1]} {
		for id, s := range v.Stats {
			if s.Total != 1 || s.Attempts != nil || v.Results[id].Attempt != 0 || s.CostUSD != v.Results[id].CostUSD {
				t.Errorf("v%d %s: got %+v", v.N, id, s)
			}
		}
	}
}

func TestRepeatsAreLimited(t *testing.T) {
	h := newServer(t)
	for _, n := range []string{"0", "11", "-1"} {
		var e struct{ Error string }
		do(t, h, "POST", refunds+"/versions", `{"text":"p","repeats":`+n+`}`, 400, &e)
		if !strings.Contains(e.Error, "from 1 to 10") {
			t.Errorf("%s: got %q", n, e.Error)
		}
	}
}

func TestProgressCountsAttempts(t *testing.T) {
	_, h, g := gated(t)
	done := background(h, "POST", refunds+"/versions", `{"text":"p","repeats":3}`)
	<-g.entered
	var b struct{ Running progress }
	do(t, h, "GET", refunds, "", 200, &b)
	if b.Running.Total != 24 || b.Running.Repeats != 3 {
		t.Errorf("got %+v", b.Running)
	}
	close(g.open)
	<-done
}

func TestEveryAttemptCountsForTheQuota(t *testing.T) {
	srv, signIn, _ := publicServerWith(t)
	ana := signIn("1")
	var list []summary
	ana.do("GET", "/api/projects", "", 200, &list)
	key, at := "runs gh:1", "/api/projects/"+list[0].ID+"/versions"
	before := srv.limits.used[key]
	ana.do("POST", at, `{"text":"p","repeats":4}`, 200, nil)
	if got := srv.limits.used[key] - before; got != 4 {
		t.Errorf("4 repeats counted as %d", got)
	}
	srv.limits.used[key] = runsPerHour - 2
	ana.do("POST", at, `{"text":"p","repeats":3}`, 429, nil)
	ana.do("POST", at, `{"text":"p","repeats":2}`, 200, nil)
}

func TestTheFirstFailureIsWorthOpening(t *testing.T) {
	run := func(n int, pass bool) trace.Trace {
		return trace.Trace{ID: fmt.Sprint(n), Attempt: n, CostUnknown: n == 3, Checks: []trace.Check{{Pass: pass}}}
	}
	for _, tt := range []struct {
		want string
		runs []trace.Trace // as the database may return them
	}{
		{"1", []trace.Trace{run(3, true), run(1, true), run(2, true)}},
		{"2", []trace.Trace{run(3, false), run(2, false), run(1, true)}},
	} {
		if worth, s := tally(tt.runs); worth.ID != tt.want || !s.CostUnknown || s.Attempts[2].ID != "3" {
			t.Errorf("got %s, want %s: %+v", worth.ID, tt.want, s)
		}
	}
}

