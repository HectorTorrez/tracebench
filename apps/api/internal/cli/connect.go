package cli

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tracebench/internal/agent"
)

const connectUsage = `Usage: tracebench connect [URL]

Lets your account on a TraceBench server run models from this computer, through Claude Code,
Codex, Antigravity CLI, Ollama or OpenCode. Keep it open while you use TraceBench. Without
a URL it connects to the last server.

The server sends prompts and gets the answers. It never gets your sign-in, and the models
can't use anything on this computer. What they answer counts towards your plan or runs locally.

Environment:
  TRACEBENCH_KEY  the key from Account in that server. It is asked for if there is none,
                  and kept for the next time
`

const (
	turnsAtOnce   = 4
	agentsAtOnce  = 4
	aliveEvery    = 15 * time.Second
	connectAnswer = 20 << 20
)

type connection struct {
	URL string `json:"url"`
	Key string `json:"key"`
}

func connectionFile() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "tracebench", "connect.json"), err
}

func (a App) connect(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	rest, done, err := a.parse(fs, connectUsage, args)
	if err != nil || done {
		return err
	}
	if len(rest) > 1 {
		return misused("connect takes one URL")
	}
	var saved, c connection
	file, fileErr := connectionFile()
	if fileErr == nil {
		if data, err := os.ReadFile(file); err == nil {
			_ = json.Unmarshal(data, &saved)
		}
	}
	if len(rest) == 1 {
		c.URL = rest[0]
	} else if c.URL = saved.URL; c.URL == "" {
		return misused("say which server: tracebench connect https://...")
	}
	if c.URL, err = connectURL(c.URL); err != nil {
		return err
	}
	if c.Key = strings.TrimSpace(a.Getenv("TRACEBENCH_KEY")); c.Key == "" && saved.URL == c.URL {
		c.Key = saved.Key
	}
	ask := func() string {
		if a.Stdin == nil {
			return ""
		}
		fmt.Fprint(a.Stdout, "Key from Account: ")
		line, _ := bufio.NewReader(a.Stdin).ReadString('\n')
		return strings.TrimSpace(line)
	}
	kept := c.Key != "" && a.Getenv("TRACEBENCH_KEY") == ""
	if c.Key == "" {
		c.Key = ask()
	}
	if c.Key == "" {
		return misused("create a key in Account and set TRACEBENCH_KEY")
	}

	sessions := a.Sessions
	if sessions == nil {
		sessions = agent.Sessions
	}
	models, problems := sessions(ctx)
	for _, p := range problems {
		fmt.Fprintln(a.Stderr, "tracebench:", p)
	}
	if len(models) == 0 {
		return broken("there is no plan to use on this computer")
	}
	name, _ := os.Hostname()
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	w := &worker{app: a, connection: c, id: agent.NewID(16), name: name, models: models,
		turns: map[string]context.CancelFunc{}, agents: map[string]context.CancelFunc{},
		client: &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	err = w.alive(ctx, true)
	var no refused
	if kept && errors.As(err, &no) && no.code == http.StatusUnauthorized {
		fmt.Fprintln(a.Stdout, "The key kept on this computer doesn't work any more.")
		if key := ask(); key != "" {
			c.Key, w.Key = key, key
			err = w.alive(ctx, true)
		}
	}
	if err != nil {
		return broken("can't connect to %s: %w", c.URL, err)
	}
	if fileErr == nil {
		if err := saveConnection(file, c); err != nil {
			fmt.Fprintln(a.Stderr, "tracebench: the key wasn't kept for the next time:", err)
		}
	}
	fmt.Fprintf(a.Stdout, "Connected to %s with:\n", c.URL)
	for _, n := range agent.SessionNames(models) {
		fmt.Fprintln(a.Stdout, "  "+n)
	}
	fmt.Fprintln(a.Stdout, "Choose one in Account. Keep this open, and press Ctrl+C to disconnect.")
	return w.run(ctx)
}

func connectURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", misused("the server must be a URL like https://tracebench.example")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); u.Scheme == "http" && u.Hostname() != "localhost" && (err != nil || !ip.IsLoopback()) {
		return "", misused("%s must start with https://, or anyone on the way could read your key", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

func saveConnection(file string, c connection) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.WriteFile(file, data, 0o600)
}

type worker struct {
	connection
	app      App
	client   *http.Client
	id, name string
	models   map[string]agent.Model

	mu     sync.Mutex
	turns  map[string]context.CancelFunc
	agents map[string]context.CancelFunc
	print  sync.Mutex
}

type refused struct {
	code int
	msg  string
}

func (e refused) Error() string { return e.msg }

func (w *worker) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+w.Key)
	res, err := w.client.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, connectAnswer))
	if err != nil {
		return err
	}
	if err := readAnswer(res.StatusCode, data, out); err != nil {
		if res.StatusCode != http.StatusOK {
			return refused{res.StatusCode, err.Error()}
		}
		return err
	}
	return nil
}

func final(err error) bool {
	var r refused
	return errors.As(err, &r) && (r.code == http.StatusUnauthorized || r.code == http.StatusConflict)
}

func (w *worker) alive(ctx context.Context, first bool) error {
	w.mu.Lock()
	var mine, myAgents []string
	for id := range w.turns {
		mine = append(mine, id)
	}
	for id := range w.agents {
		myAgents = append(myAgents, id)
	}
	w.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, aliveEvery)
	defer cancel()
	var out struct {
		Pending       []string
		PendingAgents []string
	}
	if err := w.post(ctx, "/api/connect/alive", map[string]any{"computer": w.id, "name": w.name, "models": agent.SessionNames(w.models), "agents": true, "first": first}, &out); err != nil {
		return err
	}
	wanted := map[string]bool{}
	for _, id := range out.Pending {
		wanted[id] = true
	}
	wantedAgents := map[string]bool{}
	for _, id := range out.PendingAgents {
		wantedAgents[id] = true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, id := range mine {
		if stop := w.turns[id]; stop != nil && !wanted[id] {
			stop()
		}
	}
	for _, id := range myAgents {
		if stop := w.agents[id]; stop != nil && !wantedAgents[id] {
			stop()
		}
	}
	return nil
}

func (w *worker) run(ctx context.Context) error {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var wg sync.WaitGroup
	for range turnsAtOnce {
		wg.Go(func() {
			for ctx.Err() == nil {
				w.next(ctx)
			}
		})
	}
	for range agentsAtOnce {
		wg.Go(func() {
			for ctx.Err() == nil {
				w.nextAgent(ctx)
			}
		})
	}
	tick := time.NewTicker(aliveEvery)
	defer tick.Stop()
	lost := false
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-tick.C:
			err := w.alive(ctx, false)
			switch {
			case ctx.Err() != nil:
			case final(err):
				stop(broken("disconnected: %w", err))
			case err != nil && !lost:
				lost = true
				w.say("The server doesn't answer, trying again: %v", err)
			case err == nil && lost:
				lost = false
				w.say("Connected again")
			}
		}
	}
	wg.Wait()
	if err := context.Cause(ctx); !errors.Is(err, context.Canceled) {
		return err
	}
	bye, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_ = w.post(bye, "/api/connect/leave", map[string]string{"computer": w.id}, nil)
	return nil
}

func (w *worker) say(format string, a ...any) {
	w.print.Lock()
	defer w.print.Unlock()
	fmt.Fprintln(w.app.Stdout, time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}

func (w *worker) next(ctx context.Context) {
	var in struct{ Turn *agent.TurnRequest }
	if err := w.post(ctx, "/api/connect/next", map[string]string{"computer": w.id}, &in); err != nil {
		pause(ctx, 3*time.Second)
		return
	}
	if in.Turn == nil {
		return
	}
	turn, cancel := context.WithCancel(ctx)
	defer cancel()
	w.mu.Lock()
	w.turns[in.Turn.ID] = cancel
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		delete(w.turns, in.Turn.ID)
		w.mu.Unlock()
	}()
	start := time.Now()
	answer := in.Turn.Take(turn, w.models)
	if turn.Err() != nil {
		return
	}
	w.say("%s · %.1f s · %s", in.Turn.Model, time.Since(start).Seconds(), cmp.Or(answer.Error, "ok"))
	for try := range 3 {
		err := w.post(ctx, "/api/connect/answer", map[string]any{"computer": w.id, "answer": answer}, nil)
		var r refused
		if err == nil || ctx.Err() != nil || errors.As(err, &r) && r.code < 500 {
			return
		}
		pause(ctx, time.Duration(try+1)*time.Second)
	}
}

func (w *worker) nextAgent(ctx context.Context) {
	var in struct{ Agent *agent.AgentRequest }
	if err := w.post(ctx, "/api/connect/next", map[string]string{"computer": w.id, "kind": "agent"}, &in); err != nil {
		pause(ctx, 3*time.Second)
		return
	}
	if in.Agent == nil {
		return
	}
	call, cancel := context.WithCancel(ctx)
	defer cancel()
	w.mu.Lock()
	w.agents[in.Agent.ID] = cancel
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		delete(w.agents, in.Agent.ID)
		w.mu.Unlock()
	}()
	start := time.Now()
	answer := agent.RunLocalAgent(call, *in.Agent)
	if call.Err() != nil {
		return
	}
	status := "ok"
	if answer.Error != "" {
		status = answer.Error
	} else if answer.Status != http.StatusOK {
		status = fmt.Sprintf("HTTP %d", answer.Status)
	}
	w.say("agent %s · %.1f s · %s", in.Agent.URL, time.Since(start).Seconds(), status)
	for try := range 3 {
		err := w.post(ctx, "/api/connect/answer", map[string]any{"computer": w.id, "agent": answer}, nil)
		var r refused
		if err == nil || ctx.Err() != nil || errors.As(err, &r) && r.code < 500 {
			return
		}
		pause(ctx, time.Duration(try+1)*time.Second)
	}
}
