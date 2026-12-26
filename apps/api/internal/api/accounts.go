package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/store"
)

const (
	sessionCookie = "tracebench_session"
	stateCookie   = "tracebench_state"
	nextCookie    = "tracebench_next"

	// What one account can use, because everyone shares the server.
	maxProjects      = 50
	runsPerHour      = 120
	bytesPerHour     = 64 << 20
	exportsPerHour   = 10_000
	maxStored        = 256 << 20 // of runs and received traces
	maxReceived      = 1000
	maxReceivedBytes = 64 << 20
	maxTraceSpans    = 10_000
	maxTraceBytes    = 16 << 20
)

// GitHub signs people in with an OAuth app. It asks for no permissions: the public
// profile is enough to tell accounts apart.
type GitHub struct {
	ClientID, ClientSecret string
	Web, API               string // other addresses, for tests
}

type userKey struct{}

func userOf(r *http.Request) store.User {
	u, _ := r.Context().Value(userKey{}).(store.User)
	return u
}

func withUser(r *http.Request, u store.User) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), userKey{}, u))
}

// data is the store limited to whoever makes the request (active team or personal user).
func (s *Server) data(r *http.Request) *store.Store { return s.store.As(s.ownerID(r)) }

// personal is the store of the person who makes the request, whatever team is active. The
// account page is about them, never about the team.
func (s *Server) personal(r *http.Request) *store.Store { return s.store.As(userOf(r).ID) }

// lock keeps one person's sign-ins and account deletion apart, without making others wait.
func (s *Server) lock(user string) (unlock func()) {
	mu, _ := s.locks.LoadOrStore(user, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	return mu.(*sync.Mutex).Unlock
}

func (s *Server) session(r *http.Request) (store.User, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return store.User{}, store.ErrNotFound
	}
	return s.store.UserBySession(r.Context(), c.Value)
}

// private lets only signed-in people through. Without accounts it does nothing.
func (s *Server) private(next http.HandlerFunc) http.HandlerFunc {
	if s.github == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := s.session(r)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				err = httpError{http.StatusUnauthorized, "sign in first"}
			}
			handle(func(*http.Request) (any, error) { return nil, err })(w, r)
			return
		}
		r = withUser(r, u)
		if team := s.resolveActiveTeam(r, u.ID); team != nil {
			r = withTeam(r, team)
		}
		next(w, r)
	}
}

// modelFor is the server's model or, with accounts, the active team's or person's model.
func (s *Server) modelFor(r *http.Request) (agent.Model, error) {
	if s.github == nil {
		return s.model, nil
	}
	if team := teamOf(r); team != nil && team.Model != "" {
		key, err := s.data(r).ModelKey(r.Context())
		if err != nil {
			return nil, err
		}
		if key == "" {
			return nil, httpError{http.StatusUnprocessableEntity, "save your API key again in Account"}
		}
		return agent.ClaudeWithKey(team.Model, key), nil
	}
	u := userOf(r)
	if u.Model == "" {
		return s.model, nil
	}
	if agent.UsesSession(u.Model) {
		return s.computers.model(u.ID, u.Model), nil
	}
	key, err := s.store.As(u.ID).ModelKey(r.Context())
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, httpError{http.StatusUnprocessableEntity, "save your API key again in Account"}
	}
	return agent.ClaudeWithKey(u.Model, key), nil
}

// limiter counts what each account used in the current hour.
type limiter struct {
	mu   sync.Mutex
	hour int64
	used map[string]int
}

func (l *limiter) allow(key string, n, limit int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if hour := time.Now().Unix() / 3600; hour != l.hour || l.used == nil {
		l.hour, l.used = hour, map[string]int{}
	}
	if l.used[key]+n > limit {
		return false
	}
	l.used[key] += n
	return true
}

func (s *Server) spend(r *http.Request, what string, n, limit int) error {
	if s.github == nil || s.limits.allow(what+" "+s.ownerID(r), n, limit) {
		return nil
	}
	return httpError{http.StatusTooManyRequests, "you reached this hour's limit: try again in the next one"}
}

func setCookie(w http.ResponseWriter, r *http.Request, name, value string, age time.Duration) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(age.Seconds()),
		Secure: secure(r)}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// localPath is where to go after signing in: a page of this site, or the first one. A link
// to sign in must not be able to send people to another site.
func localPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || len(raw) > 2048 ||
		!strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.Contains(u.Path, "\\") ||
		strings.HasPrefix(u.Path, "/auth/") || strings.HasPrefix(u.Path, "/api/") {
		return "/"
	}
	q := u.Query()
	q.Del("signin")
	return (&url.URL{Path: u.Path, RawQuery: q.Encode()}).String()
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	state := rand.Text()
	setCookie(w, r, stateCookie, state, 10*time.Minute)
	setCookie(w, r, nextCookie, url.QueryEscape(localPath(r.URL.Query().Get("next"))), 10*time.Minute)
	q := url.Values{"client_id": {s.github.ClientID}, "state": {state}}
	http.Redirect(w, r, cmp.Or(s.github.Web, "https://github.com")+"/login/oauth/authorize?"+q.Encode(), http.StatusFound)
}

func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	next := "/"
	if c, err := r.Cookie(nextCookie); err == nil {
		if raw, err := url.QueryUnescape(c.Value); err == nil {
			next = localPath(raw)
		}
	}
	setCookie(w, r, stateCookie, "", 0)
	setCookie(w, r, nextCookie, "", 0)
	if err := s.signIn(w, r); err != nil {
		log.Printf("sign in: %v", err)
		sep := "?"
		if strings.Contains(next, "?") {
			sep = "&"
		}
		http.Redirect(w, r, next+sep+"signin=failed", http.StatusFound)
		return
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) error {
	state, err := r.Cookie(stateCookie)
	got := r.URL.Query().Get("state")
	if err != nil || got == "" || subtle.ConstantTimeCompare([]byte(state.Value), []byte(got)) != 1 {
		return errors.New("the state doesn't match")
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		return errors.New("GitHub sent no code")
	}
	id, name, err := s.github.identify(r.Context(), code)
	if err != nil {
		return err
	}
	user := fmt.Sprintf("gh:%d", id)
	token, err := s.store.SignIn(r.Context(), user, name)
	if err != nil {
		return err
	}
	u, err := s.store.UserBySession(r.Context(), token)
	if err != nil {
		return err
	}
	r = withUser(r, u)
	model, err := s.modelFor(r)
	if err != nil {
		model = s.model // a key problem must not keep anyone out
	}
	unlock := s.lock(user)
	defer unlock()
	if err := s.seed(r.Context(), s.data(r), model, s.lang(r)); err != nil {
		return err
	}
	setCookie(w, r, sessionCookie, token, 30*24*time.Hour)
	return nil
}

// identify trades a code for the person's GitHub id and username.
func (g *GitHub) identify(ctx context.Context, code string) (id int64, login string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	form := url.Values{"client_id": {g.ClientID}, "client_secret": {g.ClientSecret}, "code": {code}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cmp.Or(g.Web, "https://github.com")+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var token struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := fetchJSON(req, &token); err != nil {
		return 0, "", err
	}
	if token.AccessToken == "" {
		return 0, "", fmt.Errorf("GitHub gave no token: %s", token.Error)
	}
	if req, err = http.NewRequestWithContext(ctx, http.MethodGet, cmp.Or(g.API, "https://api.github.com")+"/user", nil); err != nil {
		return 0, "", err
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	if err := fetchJSON(req, &user); err != nil {
		return 0, "", err
	}
	if user.ID == 0 {
		return 0, "", errors.New("GitHub sent no user")
	}
	return user.ID, user.Login, nil
}

func fetchJSON(req *http.Request, v any) error {
	req.Header.Set("Accept", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub answered %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(v)
}

// accountsOnly hides the account endpoints when there are none.
func (s *Server) accountsOnly(next http.HandlerFunc) http.HandlerFunc {
	if s.github == nil {
		return handle(func(*http.Request) (any, error) { return nil, store.ErrNotFound })
	}
	return next
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	handle(func(r *http.Request) (any, error) {
		if err := decode(r, &struct{}{}); err != nil {
			return nil, err // it may come from another site
		}
		if c, err := r.Cookie(sessionCookie); err == nil {
			if err := s.store.SignOut(r.Context(), c.Value); err != nil {
				log.Printf("sign out: %v", err)
			}
		}
		setCookie(w, r, sessionCookie, "", 0)
		return map[string]bool{"ok": true}, nil
	})(w, r)
}

func (s *Server) setModel(r *http.Request) (any, error) {
	var in struct{ Model, Key string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Model == "" {
		return map[string]bool{"ok": true}, s.personal(r).SetModel(r.Context(), "", "")
	}
	if agent.UsesSession(in.Model) {
		c := s.computers.of(userOf(r).ID)
		if c == nil {
			return nil, httpError{http.StatusUnprocessableEntity, errNoComputer}
		}
		if !slices.Contains(c.models, in.Model) {
			return nil, httpError{http.StatusUnprocessableEntity, "the connected computer can't use this model"}
		}
		return map[string]bool{"ok": true}, s.personal(r).SetModel(r.Context(), in.Model, "")
	}
	if !slices.Contains(agent.ClaudeModels(), in.Model) {
		return nil, httpError{http.StatusBadRequest, "there is no such model"}
	}
	key := strings.TrimSpace(in.Key)
	if key == "" { // changing only the model
		var err error
		if key, err = s.personal(r).ModelKey(r.Context()); err != nil {
			return nil, err
		}
	}
	if key == "" {
		return nil, httpError{http.StatusBadRequest, "add your Anthropic API key"}
	}
	if err := s.spend(r, "runs", 1, runsPerHour); err != nil {
		return nil, err
	}
	if err := agent.CheckKey(r.Context(), in.Model, key); err != nil {
		return nil, httpError{http.StatusUnprocessableEntity, err.Error()}
	}
	return map[string]bool{"ok": true}, s.personal(r).SetModel(r.Context(), in.Model, key)
}

func (s *Server) newTraceKey(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	key, err := s.personal(r).NewTraceKey(r.Context())
	return map[string]string{"key": key}, err
}

func (s *Server) deleteAccount(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	user := userOf(r).ID
	defer s.lock(user)()
	if err := s.stopJobs(r.Context(), errStopped, func(j *job) bool { return j.user == user }); err != nil {
		return nil, err
	}
	if err := s.personal(r).DeleteUser(r.Context()); err != nil {
		return nil, err
	}
	s.computers.drop(user, "")
	return map[string]bool{"ok": true}, nil
}
