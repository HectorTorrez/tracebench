// Package api exposes the projects, the traces and the OTLP endpoint over HTTP.
package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"math"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"tracebench/internal/agent"
	"tracebench/internal/otlp"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

const (
	maxOTLP = 8 << 20
	// A project has a few KB per case and tool.
	maxProject = 1 << 20
)

type Server struct {
	store    *store.Store
	model    agent.Model
	remote   *agent.Remote
	web      fs.FS
	packed   sync.Map // files of web in gzip, by name
	github   *GitHub  // nil without accounts
	language string
	keep     store.Limits // of received traces
	// AllowedHosts are the names, besides localhost, that this server answers to when it
	// has no accounts.
	AllowedHosts []string
	locks        sync.Map // a mutex per user, for signing in and leaving
	limits       limiter
	jobs         jobs
	decoding     chan struct{}
}

// New serves a single person, without accounts. The language is for whoever hasn't
// chosen one.
func New(ctx context.Context, st *store.Store, m agent.Model, web fs.FS, lang string) (*Server, error) {
	s := &Server{store: st, model: m, web: web, remote: agent.NewRemote(false), language: lang,
		keep: store.Limits{Traces: maxReceivedLocal}, decoding: make(chan struct{}, maxDecoding)}
	return s, s.seed(ctx, st, m, lang)
}

// NewPublic serves anyone who signs in with GitHub, each with their own data. People
// start with the simulated model and can add their own API key.
func NewPublic(st *store.Store, gh GitHub, web fs.FS, lang string) *Server {
	st = st.As("")
	st.Quota = maxStored
	return &Server{store: st, model: agent.SimModel{}, web: web, remote: agent.NewRemote(true), github: &gh, language: lang,
		keep:     store.Limits{Traces: maxReceived, Bytes: maxReceivedBytes, TraceSpans: maxTraceSpans, TraceBytes: maxTraceBytes},
		decoding: make(chan struct{}, maxDecoding)}
}

// lang is the language chosen on the page, which keeps it in a cookie so that signing in
// has it too.
func (s *Server) lang(r *http.Request) string {
	if c, err := r.Cookie("lang"); err == nil && (c.Value == project.English || c.Value == project.Spanish) {
		return c.Value
	}
	return s.language
}

// seed adds the examples when there are no projects.
func (s *Server) seed(ctx context.Context, st *store.Store, m agent.Model, lang string) error {
	existing, err := st.Projects(ctx)
	if err != nil || len(existing) > 0 {
		return err
	}
	for _, e := range project.Examples(lang) {
		e.CreatedAt = time.Now().UnixMilli()
		if s.github != nil {
			e.ID = agent.NewID(6) // each account has its own copies
		}
		// Runs from before projects existed belong to the refund store.
		versions, err := st.Prompts(ctx, e.ID)
		if err != nil {
			return err
		}
		var runs []store.Run
		if n := len(versions); n > 0 {
			e.Prompt = versions[n-1].Text
		} else if runs, err = s.runVersions(ctx, st, m, e.Project, e.Versions); err != nil {
			return err
		}
		if _, err := st.AddProject(ctx, e.Project, runs...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handle(s.health))
	mux.HandleFunc("GET /api/config", handle(s.config))
	private := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, s.private(h)) }
	private("GET /api/projects", handle(s.projects))
	private("POST /api/projects", slow(handle(s.addProject)))
	private("GET /api/projects/{id}", handle(s.bench))
	private("PUT /api/projects/{id}", handle(s.saveProject))
	private("DELETE /api/projects/{id}", handle(s.deleteProject))
	private("PUT /api/projects/{id}/agent-key", handle(s.setAgentKey))
	private("POST /api/projects/{id}/versions", slow(handle(s.addVersion)))
	private("DELETE /api/projects/{id}/run", handle(s.stopRun))
	private("POST /api/projects/{id}/reset", slow(handle(s.reset)))
	private("POST /api/rules", handle(s.rules))
	private("GET /api/traces", handle(s.traces))
	private("GET /api/traces/{id}", handle(s.trace))
	private("GET /api/traces/{id}/case", handle(s.draftCase))
	private("POST /api/traces/{id}/case", handle(s.addCase))
	private("POST /api/traces/{id}/fork", slow(handle(s.fork)))
	mux.HandleFunc("POST /v1/traces", handleExport(s.ingest))

	mux.HandleFunc("GET /auth/login", s.accountsOnly(s.login))
	mux.HandleFunc("GET /auth/callback", s.accountsOnly(s.callback))
	mux.HandleFunc("POST /api/logout", s.accountsOnly(s.logout))
	private("PUT /api/account/model", s.accountsOnly(slow(handle(s.setModel))))
	private("POST /api/account/trace-key", s.accountsOnly(handle(s.newTraceKey)))
	private("DELETE /api/account", s.accountsOnly(handle(s.deleteAccount)))
	mux.HandleFunc("GET /api/", handle(func(*http.Request) (any, error) { return nil, store.ErrNotFound }))
	mux.HandleFunc("GET /", s.static)
	return s.guard(mux)
}

func (s *Server) health(r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		log.Printf("health: %v", err)
		return nil, httpError{http.StatusServiceUnavailable, "the database doesn't answer"}
	}
	return map[string]bool{"ok": true}, nil
}

// slow is for handlers that wait on a model. The server's read timeout would cancel
// their context, so it is lifted once the body is in.
func slow(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxProject))
		if err != nil {
			http.Error(w, `{"error":"could not read the body"}`, http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
		next(w, r)
	}
}

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string { return e.msg }

func handle(fn func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxOTLP)
		v, err := fn(r)
		code := http.StatusOK
		if err != nil {
			var he httpError
			var me agent.ModelError
			var ce agent.CaseError
			switch {
			case errors.As(err, &he):
				code = he.code
			case errors.Is(err, store.ErrNotFound):
				code = http.StatusNotFound
			case errors.Is(err, agent.ErrNotForkable), errors.Is(err, agent.ErrNoTraceContent), errors.Is(err, agent.ErrOtherModel), errors.Is(err, agent.ErrNeedsModel), errors.Is(err, store.ErrSecret), errors.Is(err, store.ErrFull):
				code = http.StatusUnprocessableEntity
			case errors.As(err, &me), errors.As(err, &ce):
				log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
				code = http.StatusBadGateway
			default:
				log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
				code, err = http.StatusInternalServerError, errors.New("something went wrong on the server")
			}
			v = map[string]string{"error": err.Error()}
		}
		writeJSON(w, r, code, v)
	}
}

// decode requires a JSON content type, which also stops cross-site form posts.
func decode(r *http.Request, v any) error {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		return httpError{http.StatusUnsupportedMediaType, "send application/json"}
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxProject)).Decode(v); err != nil {
		return httpError{http.StatusBadRequest, "invalid JSON body"}
	}
	return nil
}

func blank(text string) bool { return strings.TrimSpace(text) == "" }

func validPrompt(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", httpError{http.StatusBadRequest, "the prompt is empty"}
	}
	if utf8.RuneCountInString(text) > project.MaxPrompt {
		return "", httpError{http.StatusBadRequest, project.ErrLongPrompt.Error()}
	}
	return text, nil
}

type version struct {
	store.Prompt
	// By case id. When a case ran several times, Results has the attempt worth opening: the
	// first that failed, or else the first. Stats covers them all.
	Results map[string]trace.Trace `json:"results"`
	Stats   map[string]stats       `json:"stats"`
}

// stats adds up the attempts of a case in one version. The case passes when all of them do.
type stats struct {
	Passed      int       `json:"passed"`
	Total       int       `json:"total"`
	DurationMs  float64   `json:"durationMs"`
	TokensIn    int       `json:"tokensIn"`
	TokensOut   int       `json:"tokensOut"`
	CostUSD     float64   `json:"costUsd"`
	CostUnknown bool      `json:"costUnknown,omitempty"`
	Attempts    []attempt `json:"attempts,omitempty"` // only when there are several
}

type attempt struct {
	ID     string       `json:"id"`
	Pass   bool         `json:"pass"`
	Failed *trace.Check `json:"failed,omitempty"` // the first check that failed
}

// tally returns the attempt worth opening and the sum of all of them.
func tally(runs []trace.Trace) (trace.Trace, stats) {
	slices.SortStableFunc(runs, func(a, b trace.Trace) int { return cmp.Compare(a.Attempt, b.Attempt) })
	out, worth := stats{Total: len(runs)}, -1
	for i, t := range runs {
		out.DurationMs += t.DurationMs
		out.TokensIn += t.TokensIn
		out.TokensOut += t.TokensOut
		out.CostUSD += t.CostUSD
		out.CostUnknown = out.CostUnknown || t.CostUnknown
		a := attempt{ID: t.ID, Pass: t.Passed()}
		if a.Pass {
			out.Passed++
		} else if worth < 0 {
			worth = i
		}
		if k := slices.IndexFunc(t.Checks, func(c trace.Check) bool { return !c.Pass }); k >= 0 {
			a.Failed = &t.Checks[k]
		}
		if len(runs) > 1 {
			out.Attempts = append(out.Attempts, a)
		}
	}
	return runs[max(worth, 0)], out
}

type summary struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Example  string `json:"example,omitempty"`
	Cases    int    `json:"cases"`
	Tools    int    `json:"tools"`
	Versions int    `json:"versions"`
	AgentURL string `json:"agentUrl,omitempty"`
	// Current counts the cases whose result in the latest version matches them as they
	// are now, and Passing the ones that passed every attempt.
	Current int   `json:"current"`
	Passing int   `json:"passing"`
	LastRun int64 `json:"lastRun,omitempty"`
}

func (s *Server) config(r *http.Request) (any, error) {
	type example struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var examples []example
	for _, e := range project.Examples(s.lang(r)) {
		examples = append(examples, example{e.ID, e.Name})
	}
	out := map[string]any{"model": s.model.Name(), "simulated": s.model.Simulated(), "examples": examples, "accounts": s.github != nil}
	if s.github == nil {
		return out, nil
	}
	u, err := s.session(r)
	if errors.Is(err, store.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out["user"], out["models"] = u, agent.ClaudeModels()
	if u.Model != "" {
		out["model"], out["simulated"] = u.Model, false
	}
	return out, nil
}

func (s *Server) projects(r *http.Request) (any, error) {
	all, err := s.data(r).Projects(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]summary, len(all))
	for i, p := range all {
		versions, err := s.data(r).Prompts(r.Context(), p.ID)
		if err != nil {
			return nil, err
		}
		sum := summary{ID: p.ID, Name: p.Name, Example: p.Example, Cases: len(p.Cases), Tools: len(p.Tools), Versions: len(versions), AgentURL: p.AgentURL}
		if len(versions) > 0 {
			latest := versions[len(versions)-1]
			sum.LastRun = latest.CreatedAt
			results, err := s.data(r).VersionTraces(r.Context(), p.ID, latest.ID)
			if err != nil {
				return nil, err
			}
			keys := map[string]string{}
			for _, c := range p.Cases {
				keys[c.ID] = p.Setup(c).Key()
			}
			passed := map[string]bool{}
			for _, t := range results {
				if t.FillSetup(); t.SetupKey == "" || t.SetupKey != keys[t.CaseID] {
					continue
				}
				all, seen := passed[t.CaseID]
				passed[t.CaseID] = t.Passed() && (all || !seen)
			}
			sum.Current = len(passed)
			for _, all := range passed {
				if all {
					sum.Passing++
				}
			}
		}
		out[i] = sum
	}
	return out, nil
}

func (s *Server) addProject(r *http.Request) (any, error) {
	var in struct{ Name, Example, AgentURL string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := s.roomForProject(r); err != nil {
		return nil, err
	}
	p := project.Project{Prompt: project.DefaultPrompt(s.lang(r))}
	var versions []string
	if in.Example != "" {
		e, ok := project.FindExample(in.Example, s.lang(r))
		if !ok {
			return nil, httpError{http.StatusBadRequest, "there is no such example"}
		}
		p, versions = e.Project, e.Versions
	}
	if in.Example == "" {
		p.AgentURL = in.AgentURL
	}
	p.ID, p.Name, p.CreatedAt = agent.NewID(6), cmp.Or(strings.TrimSpace(in.Name), p.Name), time.Now().UnixMilli()
	if err := p.Clean(); err != nil {
		return nil, httpError{http.StatusBadRequest, err.Error()}
	}
	if in.Example == "" {
		if err := s.validAgent(p); err != nil {
			return nil, err
		}
		return s.data(r).AddProject(r.Context(), p)
	}
	model, err := s.pay(r)
	if err != nil {
		return nil, err
	}
	runs, err := s.runVersions(r.Context(), s.data(r), model, p, versions)
	if err != nil {
		return nil, err
	}
	return s.data(r).AddProject(r.Context(), p, runs...)
}

// bench is a project with its versions and their results.
func (s *Server) bench(r *http.Request) (any, error) {
	// Read before the versions, so that a run ending now shows up in one or the other.
	running := s.running(userOf(r).ID, r.PathValue("id"))
	p, err := s.data(r).Project(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	prompts, err := s.data(r).Prompts(r.Context(), p.ID)
	if err != nil {
		return nil, err
	}
	traces, err := s.data(r).EvalTraces(r.Context(), p.ID)
	if err != nil {
		return nil, err
	}
	versions := make([]version, len(prompts))
	runs := map[int64]map[string][]trace.Trace{} // by version and case
	for _, t := range traces {
		t.FillSetup()
		t.PromptText, t.Setup = "", nil
		if runs[t.PromptID] == nil {
			runs[t.PromptID] = map[string][]trace.Trace{}
		}
		runs[t.PromptID][t.CaseID] = append(runs[t.PromptID][t.CaseID], t)
	}
	for i, v := range prompts {
		versions[i] = version{v, map[string]trace.Trace{}, map[string]stats{}}
		for id, attempts := range runs[v.ID] {
			versions[i].Results[id], versions[i].Stats[id] = tally(attempts)
		}
	}
	// A result whose key differs ran before the case or the tools were edited.
	keys := map[string]string{}
	for _, c := range p.Cases {
		keys[c.ID] = p.Setup(c).Key()
	}
	origins, err := s.origins(r, p)
	if err != nil {
		return nil, err
	}
	hasKey, err := s.data(r).HasSecret(r.Context(), store.AgentKey(p.ID))
	if err != nil {
		return nil, err
	}
	out := map[string]any{"project": p, "versions": versions, "keys": keys, "origins": origins, "hasAgentKey": hasKey}
	if running != nil {
		out["running"] = running
	}
	return out, nil
}

func (s *Server) saveProject(r *http.Request) (any, error) {
	st, id := s.data(r), r.PathValue("id")
	if _, err := st.Project(r.Context(), id); err != nil {
		return nil, err
	}
	var in project.Project
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return st.UpdateProject(r.Context(), id, func(p *project.Project) error {
		if in.Revision != 0 && in.Revision < p.Revision {
			return httpError{http.StatusConflict, "this project changed somewhere else"}
		}
		in.ID, in.Example, in.Prompt = p.ID, p.Example, cmp.Or(strings.TrimSpace(in.Prompt), p.Prompt)
		if err := in.Clean(); err != nil {
			return httpError{http.StatusBadRequest, err.Error()}
		}
		*p = in
		return s.validAgent(in)
	})
}

func (s *Server) deleteProject(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	user, id := userOf(r).ID, r.PathValue("id")
	if err := s.stopJobs(r.Context(), errStopped, func(j *job) bool { return j.user == user && j.project == id }); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.data(r).DeleteProject(r.Context(), id)
}

func (s *Server) rules(r *http.Request) (any, error) {
	var in struct{ Example, Text string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return agent.DescribeRules(in.Example, in.Text, s.lang(r)), nil
}

func (s *Server) traces(r *http.Request) (any, error) {
	q := r.URL.Query()
	before, err := number(q.Get("before"), math.MaxInt64)
	if err != nil {
		return nil, err
	}
	limit, err := number(q.Get("limit"), 200)
	if err != nil {
		return nil, err
	}
	list, err := s.data(r).Traces(r.Context(), q.Get("source"), before, int(min(limit, 1000)))
	for i := range list {
		list[i].PromptText, list[i].Setup = "", nil
	}
	return list, err
}

// number reads a positive number from the query, where it is optional.
func number(text string, otherwise int64) (int64, error) {
	if text == "" {
		return otherwise, nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n < 1 {
		return 0, httpError{http.StatusBadRequest, "before and limit must be positive numbers"}
	}
	return n, nil
}

func (s *Server) trace(r *http.Request) (any, error) {
	t, err := s.data(r).Trace(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	t.FillSetup()
	return t, nil
}

func (s *Server) ingest(r *http.Request, protobuf bool) (otlp.Export, error) {
	var none otlp.Export
	if s.github != nil {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		u, err := s.store.UserByTraceKey(r.Context(), key)
		if !ok || errors.Is(err, store.ErrNotFound) {
			return none, httpError{http.StatusUnauthorized, "send your trace key: OTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer%20<key>"}
		}
		if err != nil {
			return none, err
		}
		r = withUser(r, u)
	}
	data, done, err := s.readExport(r, protobuf)
	if err != nil {
		return none, err
	}
	defer done()
	export, err := otlp.Decode(data, protobuf)
	if err != nil {
		return none, httpError{http.StatusBadRequest, err.Error()}
	}
	rejected, reason, err := s.saveExport(r, export.Traces)
	export.Rejected += rejected
	export.Reason = cmp.Or(export.Reason, reason)
	return export, err
}
