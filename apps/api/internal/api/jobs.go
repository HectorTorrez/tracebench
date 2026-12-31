package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

const (
	maxParallel = 8
	// Running 50 cases 10 times on an agent that always times out takes over 2 hours.
	maxRunTime = 3 * time.Hour
	maxRepeats = 10
	// With accounts, how many runs and forks one person can have at once.
	maxJobs = 4
)

var (
	errStopped  = httpError{http.StatusConflict, "the run was stopped"}
	errRunning  = httpError{http.StatusConflict, "this project is already running"}
	errStopping = httpError{http.StatusServiceUnavailable, "the server is stopping"}
	errTooLong  = httpError{http.StatusGatewayTimeout, "the run took more than 3 hours, so it was stopped"}
)

// job is work that waits on a model or an agent. It doesn't depend on the browser that
// asked for it, because it may have cost money by the time the browser leaves.
type job struct {
	user, project string
	run           bool // a run holds its project; forks don't
	cancel        context.CancelCauseFunc
	done          chan struct{}
	progress      progress // guarded by jobs.mu
}

type progress struct {
	Text      string `json:"text"`
	StartedAt int64  `json:"startedAt"`
	Done      int    `json:"done"`
	Total     int    `json:"total"`
	Repeats   int    `json:"repeats,omitempty"` // times each case runs, all counted in Total
}

type jobs struct {
	mu      sync.Mutex
	all     map[*job]struct{}
	stopped bool
}

// start registers a job. The caller must call finish, and use ctx for the work.
func (s *Server) start(r *http.Request, projectID, text string, run bool) (ctx context.Context, j *job, err error) {
	j = &job{user: s.ownerID(r), project: projectID, run: run, done: make(chan struct{}),
		progress: progress{Text: text, StartedAt: time.Now().UnixMilli()}}
	s.jobs.mu.Lock()
	defer s.jobs.mu.Unlock()
	if s.jobs.stopped {
		return nil, nil, errStopping
	}
	mine := 0
	for other := range s.jobs.all {
		if other.user != j.user {
			continue
		}
		mine++
		if run && other.run && other.project == projectID {
			return nil, nil, errRunning
		}
	}
	if s.github != nil && mine >= maxJobs {
		return nil, nil, httpError{http.StatusTooManyRequests, "you have 4 runs in progress: wait for one to finish"}
	}
	ctx, stopTimer := context.WithTimeoutCause(context.WithoutCancel(r.Context()), maxRunTime, errTooLong)
	ctx, cancel := context.WithCancelCause(ctx)
	j.cancel = func(cause error) { cancel(cause); stopTimer() }
	if s.jobs.all == nil {
		s.jobs.all = map[*job]struct{}{}
	}
	s.jobs.all[j] = struct{}{}
	return ctx, j, nil
}

func (s *Server) finish(j *job) {
	s.jobs.mu.Lock()
	delete(s.jobs.all, j)
	s.jobs.mu.Unlock()
	j.cancel(nil)
	close(j.done)
}

func (s *Server) expect(j *job, cases, repeats int) {
	s.jobs.mu.Lock()
	defer s.jobs.mu.Unlock()
	j.progress.Total, j.progress.Repeats = cases*repeats, repeats
}

func (s *Server) attemptDone(j *job) {
	s.jobs.mu.Lock()
	defer s.jobs.mu.Unlock()
	j.progress.Done++
}

// running is the run in progress of a project, if any.
func (s *Server) running(user, projectID string) *progress {
	s.jobs.mu.Lock()
	defer s.jobs.mu.Unlock()
	for j := range s.jobs.all {
		if j.run && j.user == user && j.project == projectID {
			p := j.progress
			return &p
		}
	}
	return nil
}

// stopJobs cancels the jobs that match and waits for them to end.
func (s *Server) stopJobs(ctx context.Context, cause error, match func(*job) bool) error {
	s.jobs.mu.Lock()
	var found []*job
	for j := range s.jobs.all {
		if match(j) {
			found = append(found, j)
		}
	}
	s.jobs.mu.Unlock()
	for _, j := range found {
		j.cancel(cause)
	}
	for _, j := range found {
		select {
		case <-j.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Stop cancels the work in progress and refuses more, before the store closes.
func (s *Server) Stop(ctx context.Context) error {
	s.jobs.mu.Lock()
	s.jobs.stopped = true
	s.jobs.mu.Unlock()
	return s.stopJobs(ctx, errStopping, func(*job) bool { return true })
}

// runProgress is what a page asks for every second while it waits, so it stays small.
func (s *Server) runProgress(r *http.Request) (any, error) {
	if p := s.running(s.ownerID(r), r.PathValue("id")); p != nil {
		return map[string]any{"running": p}, nil
	}
	return map[string]any{"running": nil}, nil
}

func (s *Server) stopRun(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	p, err := s.data(r).Project(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	user := s.ownerID(r)
	return map[string]bool{"ok": true}, s.stopJobs(r.Context(), errStopped, func(j *job) bool { return j.run && j.user == user && j.project == p.ID })
}

// because explains an error of a job that was cancelled with the reason for it.
func because(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

// safely turns a panic into the failure of one case: outside of a request's goroutine it
// would take the whole server down.
func safely(run func() (*trace.Trace, error)) (t *trace.Trace, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("panic in a run: %v\n%s", p, debug.Stack())
			t, err = nil, agent.CaseError{Msg: "TraceBench failed while running this test: the server log has the details"}
		}
	}()
	return run()
}

// runCases runs every case the given times, a few at a time. A failure that would hit every case stops the
// others, so a real model doesn't keep spending on a version that won't be saved.
func (s *Server) runCases(ctx context.Context, st *store.Store, m agent.Model, p project.Project, prompt string, repeats int, attemptDone func()) ([]*trace.Trace, error) {
	modelName := m.Name()
	run := func(ctx context.Context, setup project.Setup) (*trace.Trace, error) {
		return agent.Run(ctx, m, prompt, setup)
	}
	if p.AgentURL != "" {
		if u, err := url.Parse(p.AgentURL); err == nil && u.Host != "" {
			modelName = "agent at " + u.Host
		}
		key, err := st.Secret(ctx, store.AgentKey(p.ID))
		if err != nil {
			return nil, err
		}
		run = func(ctx context.Context, setup project.Setup) (*trace.Trace, error) {
			return s.remote.Run(ctx, key, prompt, setup)
		}
	}
	ctx, cancel := context.WithCancelCause(agent.WithBatch(ctx))
	defer cancel(nil)
	traces := make([]*trace.Trace, len(p.Cases)*repeats)
	slots := make(chan struct{}, maxParallel)
	var wg sync.WaitGroup
	for i := range traces {
		c := p.Cases[i%len(p.Cases)]
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			setup := p.Setup(c)
			t, err := safely(func() (*trace.Trace, error) { return run(ctx, setup) })
			var failed agent.CaseError
			if errors.As(err, &failed) {
				t, err = agent.FailedRun(prompt, setup, modelName, failed), nil
			}
			if err != nil {
				cancel(err)
				return
			}
			if repeats > 1 {
				t.Attempt = i/len(p.Cases) + 1
			}
			traces[i] = t
			attemptDone()
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	return traces, nil
}

// runVersions runs the cases once per prompt.
func (s *Server) runVersions(ctx context.Context, st *store.Store, m agent.Model, p project.Project, prompts []string) ([]store.Run, error) {
	if !m.Simulated() {
		return nil, nil // a real model would spend money nobody asked to spend
	}
	var runs []store.Run
	for _, prompt := range prompts {
		traces, err := s.runCases(ctx, st, m, p, prompt, 1, func() {})
		if err != nil {
			return nil, err
		}
		runs = append(runs, store.Run{Text: prompt, Traces: traces})
	}
	return runs, nil
}

func (s *Server) addVersion(r *http.Request) (any, error) {
	in := struct {
		Text    string
		Repeats int
		Model   string
	}{Repeats: 1}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Repeats < 1 || in.Repeats > maxRepeats {
		return nil, httpError{http.StatusBadRequest, fmt.Sprintf("repeats must be a number from 1 to %d", maxRepeats)}
	}
	st := s.data(r)
	ctx, j, err := s.start(r, r.PathValue("id"), in.Text, true)
	if err != nil {
		// Someone else's project doesn't exist, whatever else is wrong.
		_, missing := st.Project(r.Context(), r.PathValue("id"))
		return nil, cmp.Or(missing, err)
	}
	defer s.finish(j)
	p, err := st.Project(ctx, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	text, err := "", error(nil) // an agent may have its own prompt
	if p.AgentURL == "" || !blank(in.Text) {
		text, err = validPrompt(in.Text)
	}
	if err != nil {
		return nil, err
	}
	if len(p.Cases) == 0 {
		return nil, httpError{http.StatusUnprocessableEntity, "add a case to this project first"}
	}
	model, err := s.payForModel(r, in.Repeats, in.Model)
	if err != nil {
		return nil, err
	}
	s.expect(j, len(p.Cases), in.Repeats)
	traces, err := s.runCases(ctx, st, model, p, text, in.Repeats, func() { s.attemptDone(j) })
	if err != nil {
		return nil, because(ctx, err)
	}
	v, err := st.AddVersion(ctx, p.ID, text, traces)
	if err == nil && s.workspace != nil {
		if updated, perr := st.Project(ctx, p.ID); perr == nil {
			_ = s.workspace.Save(updated)
		}
	}
	return v, because(ctx, err)
}

// reset puts a project made from an example back in its original state.
func (s *Server) reset(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	st := s.data(r)
	ctx, j, err := s.start(r, r.PathValue("id"), "", true)
	if err != nil {
		return nil, err
	}
	defer s.finish(j)
	p, err := st.Project(ctx, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	e, ok := project.FindExample(p.Example, s.lang(r))
	if !ok {
		return nil, httpError{http.StatusUnprocessableEntity, "only examples can be reset"}
	}
	model, err := s.pay(r)
	if err != nil {
		return nil, err
	}
	e.ID = p.ID
	runs, err := s.runVersions(ctx, st, model, e.Project, e.Versions)
	if err == nil {
		err = st.ResetProject(ctx, e.Project, runs...)
	}
	if err == nil && s.workspace != nil {
		if updated, perr := st.Project(ctx, e.Project.ID); perr == nil {
			_ = s.workspace.Save(updated)
		}
	}
	return map[string]bool{"ok": true}, because(ctx, err)
}

func (s *Server) fork(r *http.Request) (any, error) {
	var in struct{ SpanID, Prompt string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	prompt, err := validPrompt(in.Prompt)
	if err != nil {
		return nil, err
	}
	st := s.data(r)
	parent, err := st.Trace(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	parent.FillSetup()
	ctx, j, err := s.start(r, parent.ProjectID, prompt, false)
	if err != nil {
		return nil, err
	}
	defer s.finish(j)
	model, err := s.forkModel(r, parent)
	if err == nil {
		err = s.charge(r, 1)
	}
	if err != nil {
		return nil, err
	}
	t, err := safely(func() (*trace.Trace, error) { return agent.Fork(ctx, model, parent, in.SpanID, prompt) })
	if err == nil {
		err = st.AddFork(ctx, t)
	}
	if err != nil {
		return nil, because(ctx, err)
	}
	return t, nil
}

// forkModel is the model that continues a run: the one the run used, if the user can still
// use it, so that only the prompt changes. The examples come with simulated runs, which
// have to work for someone who chose a real model later. A received trace takes the user's.
func (s *Server) forkModel(r *http.Request, parent *trace.Trace) (agent.Model, error) {
	if parent.Source != trace.SourceDemo {
		return s.modelFor(r)
	}
	sim := agent.SimModel{}
	name := cmp.Or(parent.Model, sim.Name()) // as in agent.Fork
	m, err := s.modelFor(r)
	if err == nil && m.Name() == name {
		return m, nil
	}
	if name == sim.Name() {
		return sim, nil // free, whatever happens with the user's
	}
	if err != nil {
		return nil, err
	}
	// Another model only if it is paid for in the way the user chose. If not, agent.Fork
	// explains it.
	if s.github == nil {
		s.modelMu.Lock()
		offered := slices.Contains(s.modelList, name)
		s.modelMu.Unlock()
		if offered {
			return s.resolveLocalModel(r.Context(), name)
		}
		return m, nil
	}
	if agent.UsesSession(m.Name()) {
		user := userOf(r).ID
		s.computers.mu.Lock()
		defer s.computers.mu.Unlock()
		if pc := s.computers.all[user]; pc != nil && slices.Contains(pc.models, name) {
			return s.computers.model(user, name), nil
		}
	}
	return m, nil
}

// pay checks that the user can start a run, counts it and returns the model for it.
func (s *Server) pay(r *http.Request) (agent.Model, error) { return s.payFor(r, 1) }

// payFor is pay for something that costs as much as several runs.
func (s *Server) payFor(r *http.Request, runs int) (agent.Model, error) {
	return s.payForModel(r, runs, "")
}

func (s *Server) payForModel(r *http.Request, runs int, requested string) (agent.Model, error) {
	var model agent.Model
	var err error
	if requested == "" {
		model, err = s.modelFor(r)
	} else if s.github == nil {
		model, err = s.resolveLocalModel(r.Context(), requested)
	} else if agent.UsesSession(requested) {
		model = s.computers.model(userOf(r).ID, requested)
	} else {
		// In accounts mode, allow choosing among Claude models with the user's saved key.
		from := s.data(r)
		if team := teamOf(r); team != nil && team.Model == "" {
			from = s.personal(r) // the team has no key, so whoever runs pays, as in modelFor
		}
		key, kerr := from.ModelKey(r.Context())
		if kerr != nil {
			return nil, kerr
		}
		if key == "" {
			return nil, httpError{http.StatusUnprocessableEntity, "save your API key again in Account"}
		}
		valid := false
		for _, m := range agent.ClaudeModels() {
			if m == requested {
				valid = true
				break
			}
		}
		if !valid {
			return nil, httpError{http.StatusBadRequest, "there is no such model"}
		}
		model = agent.ClaudeWithKey(requested, key)
	}
	if err != nil {
		return nil, err
	}
	return model, s.charge(r, runs)
}

// charge checks that there is room for more runs and counts them.
func (s *Server) charge(r *http.Request, runs int) error {
	if err := s.data(r).Room(r.Context()); err != nil {
		return err
	}
	return s.spend(r, "runs", runs, runsPerHour)
}
