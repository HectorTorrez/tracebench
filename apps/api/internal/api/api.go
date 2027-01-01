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
	"tracebench/internal/workspace"
)

const (
	maxOTLP    = 8 << 20
	maxProject = 8 << 20
)

type Server struct {
	store        *store.Store
	model        agent.Model
	modelMu      sync.Mutex
	models       map[string]agent.Model
	modelList    []string
	remote       *agent.Remote
	web          fs.FS
	packed       sync.Map
	github       *GitHub
	workspace    *workspace.Workspace
	language     string
	keep         store.Limits
	AllowedHosts []string
	locks        sync.Map
	limits       limiter
	jobs         jobs
	decoding     chan struct{}
	computers    computers
	modelTokens  modelTokens
	downloads    string
}

func (s *Server) SetModels(names []string) {
	s.modelMu.Lock()
	defer s.modelMu.Unlock()
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		n = strings.TrimSpace(n)
		if n == "" || seen[n] {
			return
		}
		seen[n] = true
		out = append(out, n)
	}
	if s.model != nil && !s.model.Simulated() {
		add(s.model.Name())
	}
	for _, n := range names {
		add(n)
	}
	s.modelList = out
}

func (s *Server) resolveLocalModel(ctx context.Context, name string) (agent.Model, error) {
	name = strings.TrimSpace(name)
	if name == "" || (s.model != nil && name == s.model.Name()) {
		return s.model, nil
	}
	if name == "sim-1" || name == (agent.SimModel{}).Name() {
		return agent.SimModel{}, nil
	}
	s.modelMu.Lock()
	cached := s.models[name]
	s.modelMu.Unlock()
	if cached != nil {
		return cached, nil
	}
	m, err := agent.NewModel(ctx, name)
	if err != nil {
		return nil, httpError{http.StatusBadRequest, err.Error()}
	}
	s.modelMu.Lock()
	if s.models == nil {
		s.models = map[string]agent.Model{}
	}
	s.models[name] = m
	s.modelMu.Unlock()
	return m, nil
}

func New(ctx context.Context, st *store.Store, m agent.Model, web fs.FS, lang string) (*Server, error) {
	s := &Server{store: st, model: m, web: web, remote: agent.NewRemote(false), language: lang,
		keep: store.Limits{Traces: maxReceivedLocal}, decoding: make(chan struct{}, maxDecoding)}
	return s, s.seed(ctx, st, m, lang)
}

func NewWorkspace(ctx context.Context, st *store.Store, m agent.Model, web fs.FS, lang string, ws *workspace.Workspace) (*Server, error) {
	s := &Server{store: st, model: m, web: web, remote: agent.NewRemote(false), workspace: ws, language: lang,
		keep: store.Limits{Traces: maxReceivedLocal}, decoding: make(chan struct{}, maxDecoding)}
	if ws != nil {
		if err := ws.Sync(ctx, st); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func NewPublic(st *store.Store, gh GitHub, web fs.FS, lang string) *Server {
	st = st.As("")
	st.Quota = maxStored
	return &Server{store: st, model: agent.SimModel{}, web: web, remote: agent.NewRemote(true), github: &gh, language: lang,
		keep:     store.Limits{Traces: maxReceived, Bytes: maxReceivedBytes, TraceSpans: maxTraceSpans, TraceBytes: maxTraceBytes},
		decoding: make(chan struct{}, maxDecoding)}
}

func (s *Server) lang(r *http.Request) string {
	if c, err := r.Cookie("lang"); err == nil && (c.Value == project.English || c.Value == project.Spanish) {
		return c.Value
	}
	return s.language
}

func (s *Server) seed(ctx context.Context, st *store.Store, m agent.Model, lang string) error {
	existing, err := st.Projects(ctx)
	if err != nil || len(existing) > 0 {
		return err
	}
	for _, e := range project.Examples(lang) {
		e.CreatedAt = time.Now().UnixMilli()
		if s.github != nil {
			e.ID = agent.NewID(6)
		}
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
	mux.HandleFunc("GET /api/share/{token}", handle(s.publicShare))
	mux.HandleFunc("GET /api/share/{token}/traces/{id}", handle(s.publicShareTrace))
	mux.HandleFunc("POST /api/ci/publish", s.ciAuth(slow(handle(s.publishCI))))
	private := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, s.private(h)) }
	private("GET /api/workspace", handle(s.workspaceInfo))
	private("GET /api/projects", handle(s.projects))
	private("POST /api/projects", slow(handle(s.addProject)))
	private("GET /api/projects/{id}", handle(s.bench))
	private("PUT /api/projects/{id}", handle(s.saveProject))
	private("DELETE /api/projects/{id}", handle(s.deleteProject))
	private("PUT /api/projects/{id}/agent-key", handle(s.setAgentKey))
	private("POST /api/projects/{id}/versions", slow(handle(s.addVersion)))
	private("PUT /api/projects/{id}/versions/{vid}", handle(s.updateVersion))
	private("GET /api/projects/{id}/run", handle(s.runProgress))
	private("DELETE /api/projects/{id}/run", handle(s.stopRun))
	private("POST /api/projects/{id}/try-agent", slow(handle(s.tryAgent)))
	private("POST /api/projects/{id}/suggest", slow(handle(s.suggestCases)))
	private("POST /api/projects/{id}/suggest-fix", slow(handle(s.suggestFix)))
	private("POST /api/projects/{id}/reset", slow(handle(s.reset)))
	private("POST /api/rules", handle(s.rules))
	private("GET /api/traces", handle(s.traces))
	private("POST /api/traces/delete", handle(s.deleteTraces))
	private("GET /api/traces/{id}", handle(s.trace))
	private("GET /api/traces/{id}/case", handle(s.draftCase))
	private("POST /api/traces/{id}/case", handle(s.addCase))
	private("POST /api/traces/{id}/preview-checks", handle(s.previewChecks))
	private("POST /api/traces/{id}/fork", slow(handle(s.fork)))
	private("GET /api/shares", handle(s.shares))
	private("POST /api/shares", handle(s.createShare))
	private("DELETE /api/shares/{token}", handle(s.deleteShare))
	private("GET /api/tokens", handle(s.tokens))
	private("POST /api/tokens", handle(s.createToken))
	private("DELETE /api/tokens/{id}", handle(s.deleteToken))
	mux.HandleFunc("POST /v1/traces", handleExport(s.ingest))
	mux.HandleFunc("GET /v1/models", handle(s.proxyModels))
	mux.HandleFunc("POST /v1/chat/completions", slow(s.proxyChat))

	mux.HandleFunc("GET /auth/login", s.accountsOnly(s.login))
	mux.HandleFunc("GET /auth/callback", s.accountsOnly(s.callback))
	mux.HandleFunc("POST /api/logout", s.accountsOnly(s.logout))
	private("GET /api/teams", s.accountsOnly(handle(s.teams)))
	private("POST /api/teams", s.accountsOnly(s.createTeam))
	private("POST /api/teams/switch", s.accountsOnly(s.switchTeam))
	private("POST /api/teams/join", s.accountsOnly(s.joinTeam))
	private("POST /api/teams/{id}/invites", s.accountsOnly(handle(s.createTeamInvite)))
	private("DELETE /api/teams/{id}/members/{userId}", s.accountsOnly(s.removeTeamMember))
	private("DELETE /api/teams/{id}", s.accountsOnly(s.deleteTeam))
	private("PUT /api/teams/{id}/model", s.accountsOnly(slow(handle(s.setTeamModel))))
	private("POST /api/teams/{id}/trace-key", s.accountsOnly(handle(s.newTeamTraceKey)))
	private("PUT /api/account/model", s.accountsOnly(slow(handle(s.setModel))))
	private("GET /api/account/computer", s.accountsOnly(handle(s.computer)))
	private("POST /api/account/computer", s.accountsOnly(handle(s.newConnectKey)))
	private("DELETE /api/account/computer", s.accountsOnly(handle(s.disconnect)))
	mux.HandleFunc("POST /api/connect/alive", s.accountsOnly(handle(s.connectAlive)))
	mux.HandleFunc("POST /api/connect/next", s.accountsOnly(slow(handle(s.connectNext))))
	mux.HandleFunc("POST /api/connect/answer", s.accountsOnly(handle(s.connectAnswer)))
	mux.HandleFunc("POST /api/connect/leave", s.accountsOnly(handle(s.connectLeave)))
	private("POST /api/account/trace-key", s.accountsOnly(handle(s.newTraceKey)))
	private("DELETE /api/account", s.accountsOnly(s.deleteAccount))
	mux.HandleFunc("GET /api/", handle(func(*http.Request) (any, error) { return nil, store.ErrNotFound }))
	mux.HandleFunc("GET /install.sh", s.install)
	mux.HandleFunc("GET /download/{name}", s.download)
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

func slow(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxProject))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeJSON(w, r, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body too large"})
				return
			}
			writeJSON(w, r, http.StatusBadRequest, map[string]string{"error": "could not read the body"})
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
			case errors.Is(err, agent.ErrNotForkable), errors.Is(err, agent.ErrNoTraceContent), errors.Is(err, agent.ErrOtherModel), errors.Is(err, agent.ErrNeedsModel), errors.Is(err, agent.ErrSuggestNeedsModel), errors.Is(err, store.ErrSecret), errors.Is(err, store.ErrFull):
				code = http.StatusUnprocessableEntity
			case errors.As(err, &me), errors.As(err, &ce):
				log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
				code = http.StatusBadGateway
			default:
				if tc, ok := teamError(err); ok {
					code = tc
				} else {
					log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
					code, err = http.StatusInternalServerError, errors.New("something went wrong on the server")
				}
			}
			v = map[string]string{"error": err.Error()}
		}
		writeJSON(w, r, code, v)
	}
}

func decode(r *http.Request, v any) error {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		return httpError{http.StatusUnsupportedMediaType, "send application/json"}
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxProject)).Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return httpError{http.StatusRequestEntityTooLarge, "request body too large"}
		}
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
	Results map[string]trace.Trace `json:"results"`
	Stats   map[string]stats       `json:"stats"`
}

type stats struct {
	Passed      int       `json:"passed"`
	Total       int       `json:"total"`
	DurationMs  float64   `json:"durationMs"`
	TokensIn    int       `json:"tokensIn"`
	TokensOut   int       `json:"tokensOut"`
	CostUSD     float64   `json:"costUsd"`
	CostUnknown bool      `json:"costUnknown,omitempty"`
	Attempts    []attempt `json:"attempts,omitempty"`
}

type attempt struct {
	ID     string       `json:"id"`
	Pass   bool         `json:"pass"`
	Failed *trace.Check `json:"failed,omitempty"`
}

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
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Example    string        `json:"example,omitempty"`
	FilePath   string        `json:"filePath,omitempty"`
	PromptFile string        `json:"promptFile,omitempty"`
	Cases      int           `json:"cases"`
	Tools      int           `json:"tools"`
	Versions   int           `json:"versions"`
	AgentURL   string        `json:"agentUrl,omitempty"`
	Current    int           `json:"current"`
	Passing    int           `json:"passing"`
	LastRun    int64         `json:"lastRun,omitempty"`
	Trend      []store.Score `json:"trend"`
}

const maxTrend = 20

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
	if s.workspace != nil {
		out["workspace"] = s.workspace.Info()
	}
	if s.github == nil {
		s.modelMu.Lock()
		if len(s.modelList) > 0 {
			out["models"] = slices.Clone(s.modelList)
		}
		s.modelMu.Unlock()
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
	if baseURL, berr := s.store.As(u.ID).ModelBaseURL(r.Context()); berr == nil && baseURL != "" {
		out["baseUrl"] = baseURL
	}
	var avail []string
	addAvail := func(m string) {
		if m != "" && !slices.Contains(avail, m) {
			avail = append(avail, m)
		}
	}
	if teams, terr := s.store.Teams(r.Context(), u.ID); terr == nil {
		out["teams"] = teams
	}
	if active := s.resolveActiveTeam(r, u.ID); active != nil {
		out["activeTeam"] = active
		if active.Model != "" {
			out["model"], out["simulated"] = active.Model, false
			addAvail(active.Model)
			teamBaseURL, _ := s.store.As(store.TeamOwnerID(active.ID)).ModelBaseURL(r.Context())
			if teamBaseURL != "" {
				out["baseUrl"] = teamBaseURL
			}
			for _, m := range agent.ProviderModels(active.Model, teamBaseURL) {
				addAvail(m)
			}
		}
	}
	if u.Model != "" {
		if out["simulated"] == true {
			out["model"], out["simulated"] = u.Model, false
		}
		addAvail(u.Model)
		if active, _ := out["activeTeam"].(*store.Team); active == nil || active.Model == "" {
			userBaseURL, _ := s.store.As(u.ID).ModelBaseURL(r.Context())
			for _, m := range agent.ProviderModels(u.Model, userBaseURL) {
				addAvail(m)
			}
		}
	}
	if pc := s.computers.of(u.ID); pc != nil {
		for _, m := range pc.models {
			addAvail(m)
		}
	}
	if len(avail) > 0 {
		out["availableModels"] = avail
	}
	return out, nil
}

func (s *Server) workspaceInfo(r *http.Request) (any, error) {
	if s.workspace == nil {
		return nil, store.ErrNotFound
	}
	if err := s.workspace.Sync(r.Context(), s.data(r)); err != nil {
		return nil, err
	}
	return s.workspace.Info(), nil
}

func (s *Server) projects(r *http.Request) (any, error) {
	if s.workspace != nil {
		if err := s.workspace.Sync(r.Context(), s.data(r)); err != nil {
			return nil, err
		}
	}
	all, err := s.data(r).Projects(r.Context())
	if err != nil {
		return nil, err
	}
	trends, err := s.data(r).Trends(r.Context())
	if err != nil {
		return nil, err
	}
	latest, err := s.data(r).Latest(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]summary, len(all))
	for i, p := range all {
		sum := summary{ID: p.ID, Name: p.Name, Example: p.Example, Cases: len(p.Cases), Tools: len(p.Tools), AgentURL: p.AgentURL, Trend: []store.Score{}}
		if s.workspace != nil {
			sum.FilePath, sum.PromptFile, _ = s.workspace.FileOf(p.ID)
		}
		if trend := trends[p.ID]; len(trend) > 0 {
			sum.Versions, sum.LastRun = len(trend), trend[len(trend)-1].CreatedAt
			sum.Trend = trend[max(0, len(trend)-maxTrend):]
		}
		keys := map[string]string{}
		for _, c := range p.Cases {
			keys[c.ID] = p.Setup(c).Key()
		}
		for _, c := range latest[p.ID] {
			if c.SetupKey == "" || c.SetupKey != keys[c.CaseID] {
				continue
			}
			sum.Current++
			if c.Passed {
				sum.Passing++
			}
		}
		out[i] = sum
	}
	return out, nil
}

func (s *Server) addProject(r *http.Request) (any, error) {
	var in struct {
		Name, Example, AgentURL string
		Project                 *project.Project
	}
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
	if in.Project != nil {
		if in.Example != "" {
			return nil, httpError{http.StatusBadRequest, "send a project or an example, not both"}
		}
		def := *in.Project
		if _, known := project.FindExample(def.Example, s.lang(r)); !known {
			def.Example = ""
		}
		def.Prompt = cmp.Or(strings.TrimSpace(def.Prompt), p.Prompt)
		for i := range def.Cases {
			def.Cases[i].TraceID = ""
		}
		p = def
	}
	p.ID, p.Name, p.CreatedAt = agent.NewID(6), cmp.Or(strings.TrimSpace(in.Name), p.Name), time.Now().UnixMilli()
	if err := p.Clean(); err != nil {
		return nil, httpError{http.StatusBadRequest, err.Error()}
	}
	if in.Example == "" {
		if err := s.validAgent(p); err != nil {
			return nil, err
		}
		if s.workspace != nil {
			if _, err := s.workspace.Create(&p); err != nil {
				return nil, err
			}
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
	if s.workspace != nil {
		if _, err := s.workspace.Create(&p); err != nil {
			return nil, err
		}
	}
	return s.data(r).AddProject(r.Context(), p, runs...)
}

func (s *Server) bench(r *http.Request) (any, error) {
	if s.workspace != nil {
		if err := s.workspace.Sync(r.Context(), s.data(r)); err != nil {
			return nil, err
		}
	}
	running := s.running(s.ownerID(r), r.PathValue("id"))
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
	runs := map[int64]map[string][]trace.Trace{}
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
	if s.workspace != nil {
		if fp, pf, ok := s.workspace.FileOf(p.ID); ok {
			out["filePath"] = fp
			if pf != "" {
				out["promptFile"] = pf
			}
		}
	}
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
	saved, err := st.UpdateProject(r.Context(), id, func(p *project.Project) error {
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
	if err == nil && s.workspace != nil {
		if werr := s.workspace.Save(saved); werr != nil {
			return nil, werr
		}
	}
	return saved, err
}

func (s *Server) updateVersion(r *http.Request) (any, error) {
	vid, err := strconv.ParseInt(r.PathValue("vid"), 10, 64)
	if err != nil || vid <= 0 {
		return nil, httpError{http.StatusBadRequest, "invalid version id"}
	}
	var in struct {
		Label  *string `json:"label"`
		Pinned *bool   `json:"pinned"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := s.data(r).SetVersionMeta(r.Context(), r.PathValue("id"), vid, in.Label, in.Pinned); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) deleteProject(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	user, id := s.ownerID(r), r.PathValue("id")
	if err := s.stopJobs(r.Context(), errStopped, func(j *job) bool { return j.user == user && j.project == id }); err != nil {
		return nil, err
	}
	if err := s.data(r).DeleteProject(r.Context(), id); err != nil {
		return nil, err
	}
	if s.workspace != nil {
		if err := s.workspace.Delete(id); err != nil {
			return nil, err
		}
	}
	return map[string]bool{"ok": true}, nil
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
	f := store.Filter{Source: q.Get("source"), Service: q.Get("service"), Before: before, Search: q.Get("q"), Project: q.Get("project"), Limit: int(min(limit, 1000))}
	switch status := q.Get("status"); status {
	case "":
	case "failed", "ok":
		failed := status == "failed"
		f.Failed = &failed
	default:
		return nil, httpError{http.StatusBadRequest, "status must be failed or ok"}
	}
	list, err := s.data(r).Traces(r.Context(), f)
	if err != nil {
		return nil, err
	}
	var tested map[string]*trace.TestedRef
	if f.Source == "" || f.Source == trace.SourceOTLP {
		if projects, perr := s.data(r).Projects(r.Context()); perr == nil {
			tested = map[string]*trace.TestedRef{}
			for _, p := range projects {
				for _, c := range p.Cases {
					if c.TraceID != "" {
						tested[c.TraceID] = &trace.TestedRef{ProjectID: p.ID, ProjectName: p.Name, CaseID: c.ID}
					}
				}
			}
		}
	}
	for i := range list {
		list[i].PromptText, list[i].Setup = "", nil
		if tested != nil {
			list[i].TestedBy = tested[list[i].ID]
		}
	}
	return list, nil
}

func (s *Server) deleteTraces(r *http.Request) (any, error) {
	var in struct{ IDs []string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if len(in.IDs) == 0 || len(in.IDs) > 1000 {
		return nil, httpError{http.StatusBadRequest, "choose from 1 to 1000 traces"}
	}
	n, err := s.data(r).DeleteTraces(r.Context(), in.IDs)
	return map[string]int{"deleted": n}, err
}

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
		ownerID, err := s.store.OwnerByTraceKey(r.Context(), key)
		if !ok || errors.Is(err, store.ErrNotFound) {
			return none, httpError{http.StatusUnauthorized, "send your trace key: OTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer%20<key>"}
		}
		if err != nil {
			return none, err
		}
		r = withOwner(r, ownerID)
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
