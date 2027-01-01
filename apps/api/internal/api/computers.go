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

const (
	errNoComputer  = "your computer isn't connected: run tracebench connect on it"
	errLostAnswer  = "your computer disconnected before the model answered"
	errOldComputer = "update tracebench on your computer to run local agents"
	maxPlanModels  = 500
	maxComputerTag = 100
)

var (
	computerGone = 45 * time.Second
	turnWait     = 20 * time.Second
	turnTimeout  = 6 * time.Minute
)

type computers struct {
	mu  sync.Mutex
	all map[string]*computer
}

type computer struct {
	id, name      string
	models        []string
	agents        bool
	turns         chan *turn
	agentCalls    chan *agentCall
	gone          chan struct{}
	why           error
	timer         *time.Timer
	pending       map[string]*turn
	pendingAgents map[string]*agentCall
}

type turn struct {
	agent.TurnRequest
	answer chan agent.TurnAnswer
	lost   chan struct{}
}

type agentCall struct {
	agent.AgentRequest
	answer chan agent.AgentAnswer
	lost   chan struct{}
}

func (c *computers) of(user string) *computer {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.all[user]
}

func (c *computers) alive(user, id, name string, models []string, agents, first bool) (*computer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pc := c.all[user]
	if !first && pc != nil && pc.id != id {
		return nil, httpError{http.StatusConflict, "another computer connected with this key"}
	}
	if pc == nil || pc.id != id {
		if pc != nil {
			c.remove(user, pc, agent.Unavailable(errLostAnswer))
		}
		pc = &computer{id: id, agents: agents, turns: make(chan *turn), agentCalls: make(chan *agentCall), gone: make(chan struct{}),
			pending: map[string]*turn{}, pendingAgents: map[string]*agentCall{}}
		pc.timer = time.AfterFunc(computerGone, func() { c.drop(user, id) })
		if c.all == nil {
			c.all = map[string]*computer{}
		}
		c.all[user] = pc
		pc.name, pc.models = name, models
	}
	pc.timer.Reset(computerGone)
	return pc, nil
}

func (c *computers) drop(user, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if pc := c.all[user]; pc != nil && (id == "" || pc.id == id) {
		c.remove(user, pc, agent.Unavailable(errLostAnswer))
	}
}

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

func (c *computers) runAgent(ctx context.Context, user string, req agent.AgentRequest) (agent.AgentAnswer, error) {
	pc := c.of(user)
	if pc == nil {
		return agent.AgentAnswer{}, agent.Unavailable(errNoComputer)
	}
	if !pc.agents {
		return agent.AgentAnswer{}, agent.Unavailable(errOldComputer)
	}
	call := &agentCall{AgentRequest: req, answer: make(chan agent.AgentAnswer, 1), lost: make(chan struct{}, 1)}
	c.mu.Lock()
	pc.pendingAgents[call.ID] = call
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(pc.pendingAgents, call.ID)
		c.mu.Unlock()
	}()
	for {
		select {
		case pc.agentCalls <- call:
		case <-pc.gone:
			return agent.AgentAnswer{}, pc.why
		case <-ctx.Done():
			return agent.AgentAnswer{}, ctx.Err()
		}
		limit := time.NewTimer(turnTimeout)
		select {
		case a := <-call.answer:
			limit.Stop()
			return a, nil
		case <-call.lost:
			limit.Stop()
		case <-pc.gone:
			limit.Stop()
			return agent.AgentAnswer{}, pc.why
		case <-limit.C:
			return agent.AgentAnswer{}, agent.CaseError{Msg: "your computer didn't answer in time"}
		case <-ctx.Done():
			limit.Stop()
			return agent.AgentAnswer{}, ctx.Err()
		}
	}
}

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

func (s *Server) connected(r *http.Request) (user string, err error) {
	key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	u, err := s.store.UserByConnectKey(r.Context(), strings.TrimSpace(key))
	if errors.Is(err, store.ErrNotFound) {
		return "", httpError{http.StatusUnauthorized, "this key doesn't work any more: create another one in Account"}
	}
	return u.ID, err
}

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

func (s *Server) connectAlive(r *http.Request) (any, error) {
	user, err := s.connected(r)
	if err != nil {
		return nil, err
	}
	var in struct {
		Computer, Name string
		Models         []string
		Agents         bool
		First          bool
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Computer == "" || len(in.Computer) > maxComputerTag || len([]rune(in.Name)) > maxComputerTag || len(in.Models) == 0 || len(in.Models) > maxPlanModels ||
		slices.ContainsFunc(in.Models, func(m string) bool { return !agent.UsesSession(m) || len(m) > maxComputerTag }) {
		return nil, httpError{http.StatusBadRequest, "invalid computer"}
	}
	pc, err := s.computers.alive(user, in.Computer, in.Name, in.Models, in.Agents, in.First)
	if err != nil {
		return nil, err
	}
	pending := []string{}
	pendingAgents := []string{}
	s.computers.mu.Lock()
	for id := range pc.pending {
		pending = append(pending, id)
	}
	for id := range pc.pendingAgents {
		pendingAgents = append(pendingAgents, id)
	}
	s.computers.mu.Unlock()
	return map[string]any{"pending": pending, "pendingAgents": pendingAgents}, nil
}

func (s *Server) connectNext(r *http.Request) (any, error) {
	var in struct {
		Computer string
		Kind     string
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	pc, err := s.computerFor(r, in.Computer)
	if err != nil {
		return nil, err
	}
	wait := time.NewTimer(turnWait)
	defer wait.Stop()
	if in.Kind == "agent" {
		select {
		case call := <-pc.agentCalls:
			if r.Context().Err() != nil {
				call.lost <- struct{}{}
				return nil, r.Context().Err()
			}
			return map[string]any{"agent": call.AgentRequest}, nil
		case <-pc.gone:
		case <-wait.C:
		case <-r.Context().Done():
		}
		return map[string]any{}, nil
	}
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
		Answer   *agent.TurnAnswer
		Agent    *agent.AgentAnswer
	}
	d := json.NewDecoder(io.LimitReader(r.Body, maxProject))
	d.UseNumber()
	if err := d.Decode(&in); err != nil {
		return nil, httpError{http.StatusBadRequest, "invalid JSON body"}
	}
	pc, err := s.computerFor(r, in.Computer)
	if err != nil {
		return nil, err
	}
	if in.Agent != nil {
		s.computers.mu.Lock()
		call := pc.pendingAgents[in.Agent.ID]
		delete(pc.pendingAgents, in.Agent.ID)
		s.computers.mu.Unlock()
		if call != nil {
			call.answer <- *in.Agent
		}
		return map[string]bool{"ok": true}, nil
	}
	if in.Answer != nil {
		s.computers.mu.Lock()
		t := pc.pending[in.Answer.ID]
		delete(pc.pending, in.Answer.ID)
		s.computers.mu.Unlock()
		if t != nil {
			t.answer <- *in.Answer
		}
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
