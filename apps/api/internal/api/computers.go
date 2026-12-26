package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/project"
	"tracebench/internal/store"
)

// With accounts, a person can run models with the Claude or ChatGPT plan they already pay
// for. The plan never comes here: "tracebench connect" runs on their computer, asks for
// model turns, takes them with the Claude Code or Codex installed there and sends back the
// answers. The computer always starts the connection, so it opens no ports.

const (
	errNoComputer  = "your computer isn't connected: run tracebench connect on it"
	errLostAnswer  = "your computer disconnected before the model answered"
	maxPlanModels  = 100
	maxComputerTag = 100 // characters of a name
)

// They are variables for the tests.
var (
	computerGone = 45 * time.Second // without news of a computer
	turnWait     = 20 * time.Second // that a computer waits for a turn before asking again
	turnTimeout  = 6 * time.Minute  // a bit more than the computer gives the model
)

type computers struct {
	mu  sync.Mutex
	all map[string]*computer // by user: each has one at most
}

type computer struct {
	id, name string
	models   []string
	turns    chan *turn // taken by whichever request of the computer is waiting
	gone     chan struct{}
	why      error // set before closing gone
	timer    *time.Timer
	pending  map[string]*turn // guarded by computers.mu
}

type turn struct {
	agent.TurnRequest
	answer chan agent.TurnAnswer // with room for one, so nobody waits to answer
	lost   chan struct{}         // the request that took it went away before getting it
}

func (c *computers) of(user string) *computer {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.all[user]
}

// alive records that a computer is there. A new one takes the place of the one before.
func (c *computers) alive(user, id, name string, models []string) *computer {
	c.mu.Lock()
	defer c.mu.Unlock()
	pc := c.all[user]
	if pc == nil || pc.id != id {
		if pc != nil {
			c.remove(user, pc, agent.Unavailable(errLostAnswer))
		}
		pc = &computer{id: id, turns: make(chan *turn), gone: make(chan struct{}), pending: map[string]*turn{}}
		pc.timer = time.AfterFunc(computerGone, func() { c.drop(user, id) })
		if c.all == nil {
			c.all = map[string]*computer{}
		}
		c.all[user] = pc
		pc.name, pc.models = name, models
	}
	pc.timer.Reset(computerGone)
	return pc
}

// drop forgets the user's computer, or only the one with that id if it isn't empty.
func (c *computers) drop(user, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if pc := c.all[user]; pc != nil && (id == "" || pc.id == id) {
		c.remove(user, pc, agent.Unavailable(errLostAnswer))
	}
}

// Disconnect lets every computer go when the server stops. They can't send more answers,
// so their runs end without being saved, instead of with failures that nobody caused.
func (s *Server) Disconnect() {
	s.computers.mu.Lock()
	defer s.computers.mu.Unlock()
	for user, pc := range s.computers.all {
		s.computers.remove(user, pc, errStopping)
	}
}

func (c *computers) remove(user string, pc *computer, why error) {
	pc.timer.Stop()
	pc.why = why
	close(pc.gone)
	delete(c.all, user)
}

func (c *computers) model(user, name string) agent.Model { return planModel{c, user, name} }

// planModel is a model that runs on the user's computer.
type planModel struct {
	computers  *computers
	user, name string
}

func (m planModel) Name() string    { return m.name }
func (m planModel) Simulated() bool { return false }

func (m planModel) Next(ctx context.Context, setup project.Setup, msgs []agent.Message) (agent.Turn, error) {
	pc := m.computers.of(m.user)
	if pc == nil {
		return agent.Turn{}, agent.Unavailable(errNoComputer)
	}
	t := &turn{TurnRequest: agent.TurnRequest{ID: agent.NewID(16), Model: m.name, Tools: setup.Tools, Messages: msgs},
		answer: make(chan agent.TurnAnswer, 1), lost: make(chan struct{}, 1)}
	m.computers.mu.Lock()
	pc.pending[t.ID] = t
	m.computers.mu.Unlock()
	defer func() {
		m.computers.mu.Lock()
		delete(pc.pending, t.ID)
		m.computers.mu.Unlock()
	}()
	for {
		// It may be busy with other turns.
		select {
		case pc.turns <- t:
		case <-pc.gone:
			return agent.Turn{}, pc.why
		case <-ctx.Done():
			return agent.Turn{}, ctx.Err()
		}
		limit := time.NewTimer(turnTimeout)
		select {
		case a := <-t.answer:
			limit.Stop()
			return a.Result()
		case <-t.lost:
			limit.Stop()
		case <-pc.gone:
			limit.Stop()
			return agent.Turn{}, pc.why
		case <-limit.C:
			return agent.Turn{}, agent.CaseError{Msg: "your computer didn't answer in time"}
		case <-ctx.Done():
			limit.Stop()
			return agent.Turn{}, ctx.Err()
		}
	}
}

// connected finds who a computer works for, from its key.
func (s *Server) connected(r *http.Request) (user string, err error) {
	key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	u, err := s.store.UserByConnectKey(r.Context(), strings.TrimSpace(key))
	if errors.Is(err, store.ErrNotFound) {
		return "", httpError{http.StatusUnauthorized, "this key doesn't work any more: create another one in Account"}
	}
	return u.ID, err
}

// computerFor is the computer that makes the request, which must still be the user's.
func (s *Server) computerFor(r *http.Request, id string) (*computer, error) {
	user, err := s.connected(r)
	if err != nil {
		return nil, err
	}
	pc := s.computers.of(user)
	if pc == nil || pc.id != id {
		return nil, httpError{http.StatusConflict, "this computer isn't the connected one"}
	}
	return pc, nil
}

// connectAlive is what a computer calls first, and then every few seconds. The answer has
// the turns that still matter, so it can stop the others and spend nothing on them.
func (s *Server) connectAlive(r *http.Request) (any, error) {
	user, err := s.connected(r)
	if err != nil {
		return nil, err
	}
	var in struct {
		Computer, Name string
		Models         []string
		First          bool
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Computer == "" || len(in.Computer) > maxComputerTag || len([]rune(in.Name)) > maxComputerTag || len(in.Models) == 0 || len(in.Models) > maxPlanModels ||
		slices.ContainsFunc(in.Models, func(m string) bool { return !agent.UsesSession(m) || len(m) > maxComputerTag }) {
		return nil, httpError{http.StatusBadRequest, "invalid computer"}
	}
	// Only a computer that has just started replaces another. If not, two would keep taking
	// each other's place.
	if now := s.computers.of(user); !in.First && now != nil && now.id != in.Computer {
		return nil, httpError{http.StatusConflict, "another computer connected with this key"}
	}
	pc := s.computers.alive(user, in.Computer, in.Name, in.Models)
	pending := []string{}
	s.computers.mu.Lock()
	for id := range pc.pending {
		pending = append(pending, id)
	}
	s.computers.mu.Unlock()
	return map[string]any{"pending": pending}, nil
}

// connectNext gives the computer a turn, or nothing if none comes in a while.
func (s *Server) connectNext(r *http.Request) (any, error) {
	var in struct{ Computer string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	pc, err := s.computerFor(r, in.Computer)
	if err != nil {
		return nil, err
	}
	wait := time.NewTimer(turnWait)
	defer wait.Stop()
	select {
	case t := <-pc.turns:
		if r.Context().Err() != nil {
			t.lost <- struct{}{}
			return nil, r.Context().Err()
		}
		return map[string]any{"turn": t.TurnRequest}, nil
	case <-pc.gone:
	case <-wait.C:
	case <-r.Context().Done():
	}
	return map[string]any{}, nil
}

func (s *Server) connectAnswer(r *http.Request) (any, error) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return nil, httpError{http.StatusUnsupportedMediaType, "send application/json"}
	}
	var in struct {
		Computer string
		Answer   agent.TurnAnswer
	}
	d := json.NewDecoder(io.LimitReader(r.Body, maxProject))
	d.UseNumber() // long ids in the arguments of a tool don't fit in a float
	if err := d.Decode(&in); err != nil {
		return nil, httpError{http.StatusBadRequest, "invalid JSON body"}
	}
	pc, err := s.computerFor(r, in.Computer)
	if err != nil {
		return nil, err
	}
	s.computers.mu.Lock()
	t := pc.pending[in.Answer.ID]
	delete(pc.pending, in.Answer.ID)
	s.computers.mu.Unlock()
	if t != nil { // if not, the run was stopped
		t.answer <- in.Answer
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) connectLeave(r *http.Request) (any, error) {
	var in struct{ Computer string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	user, err := s.connected(r)
	if err != nil {
		return nil, err
	}
	if in.Computer != "" {
		s.computers.drop(user, in.Computer)
	}
	return map[string]bool{"ok": true}, nil
}

// computer is what the account page shows.
func (s *Server) computer(r *http.Request) (any, error) {
	pc := s.computers.of(userOf(r).ID)
	if pc == nil {
		return map[string]any{"connected": false, "models": []string{}, "installer": s.downloads != ""}, nil
	}
	return map[string]any{"connected": true, "name": pc.name, "models": pc.models, "installer": s.downloads != ""}, nil
}

func (s *Server) newConnectKey(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	key, err := s.personal(r).NewConnectKey(r.Context())
	if err != nil {
		return nil, err
	}
	s.computers.drop(userOf(r).ID, "")
	return map[string]string{"key": key}, nil
}

func (s *Server) disconnect(r *http.Request) (any, error) {
	if err := decode(r, &struct{}{}); err != nil {
		return nil, err
	}
	if err := s.personal(r).ForgetConnectKey(r.Context()); err != nil {
		return nil, err
	}
	s.computers.drop(userOf(r).ID, "")
	return map[string]bool{"ok": true}, nil
}
