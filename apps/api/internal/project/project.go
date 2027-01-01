package project

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

type Monitor struct {
	Service    string  `json:"service,omitempty"`
	Checks     []Check `json:"checks,omitempty"`
	WebhookURL string  `json:"webhookUrl,omitempty"`
}

type Project struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Example    string   `json:"example,omitempty"`
	Prompt     string   `json:"prompt"`
	Tools      []Tool   `json:"tools"`
	Cases      []Case   `json:"cases"`
	AgentURL   string   `json:"agentUrl,omitempty"`
	JudgeModel string   `json:"judgeModel,omitempty"`
	Monitor    *Monitor `json:"monitor,omitempty"`
	CreatedAt  int64    `json:"createdAt"`
	Revision   int      `json:"revision"`
}

type Tool struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Effect      bool       `json:"effect"`
	Params      []Param    `json:"params"`
	Responses   []Response `json:"responses"`
}

type Param struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

type Response struct {
	When   map[string]string `json:"when"`
	Result string            `json:"result"`
	Error  bool              `json:"error"`
}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Case struct {
	ID      string        `json:"id"`
	Title   string        `json:"title"`
	History []ChatMessage `json:"history,omitempty"`
	Message string        `json:"message"`
	Expect  string        `json:"expect"`
	Checks  []Check       `json:"checks"`
	Tags    []string      `json:"tags,omitempty"`
	TraceID string        `json:"traceId,omitempty"`
}

const (
	Called        = "called"
	CalledOnce    = "called_once"
	NotCalled     = "not_called"
	CalledBefore  = "called_before"
	Replies       = "replies"
	ReplyContains = "reply_contains"
	ReplyExcludes = "reply_excludes"
	ReplyMatches  = "reply_matches"
	MaxSteps      = "max_steps"
	MaxLatencyMs  = "max_latency_ms"
	MaxCostUSD    = "max_cost_usd"
	Judge         = "judge"
)

type Check struct {
	Kind   string            `json:"kind"`
	Tool   string            `json:"tool,omitempty"`
	Before string            `json:"before,omitempty"`
	Args   map[string]string `json:"args,omitempty"`
	Text   string            `json:"text,omitempty"`
	Max    float64           `json:"max,omitempty"`
}

type Setup struct {
	Example    string `json:"example,omitempty"`
	Tools      []Tool `json:"tools"`
	Case       Case   `json:"case"`
	AgentURL   string `json:"agentUrl,omitempty"`
	JudgeModel string `json:"judgeModel,omitempty"`
}

func (p Project) Setup(c Case) Setup { return Setup{p.Example, p.Tools, c, p.AgentURL, p.JudgeModel} }

func (s Setup) Key() string {
	parts := []any{s.Tools, s.Case.Message, s.Case.Checks}
	if len(s.Case.History) > 0 {
		parts = append(parts, s.Case.History)
	}
	if s.AgentURL != "" {
		parts = append(parts, s.AgentURL)
	}
	b, _ := json.Marshal(parts)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func (s Setup) Tool(name string) (Tool, bool) {
	i := slices.IndexFunc(s.Tools, func(t Tool) bool { return t.Name == name })
	if i < 0 {
		return Tool{}, false
	}
	return s.Tools[i], true
}

func (t Tool) Call(args map[string]any) (string, error) {
	for _, r := range t.Responses {
		if t.Match(r.When, args) {
			if r.Error {
				return "", errors.New(r.Result)
			}
			return r.Result, nil
		}
	}
	return "", errors.New("no test response matches these arguments")
}

const (
	MaxPrompt = 128 << 10
	maxName   = 100
	maxTools  = 100
	MaxCases  = 500
)

var (
	reName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	types  = []string{"string", "number", "integer", "boolean", "object", "array"}
)

var ErrLongPrompt = fmt.Errorf("the prompt is longer than %d characters", MaxPrompt)

func (p *Project) Clean() error {
	p.Name, p.Prompt = strings.TrimSpace(p.Name), strings.TrimSpace(p.Prompt)
	p.Tools, p.Cases = notNil(p.Tools), notNil(p.Cases)
	switch {
	case p.Name == "":
		return errors.New("the project needs a name")
	case utf8.RuneCountInString(p.Name) > maxName:
		return errors.New("the project name is too long")
	case utf8.RuneCountInString(p.Prompt) > MaxPrompt:
		return ErrLongPrompt
	case len(p.Tools) > maxTools:
		return fmt.Errorf("a project can have up to %d tools", maxTools)
	case len(p.Cases) > MaxCases:
		return fmt.Errorf("a project can have up to %d cases", MaxCases)
	}

	if p.AgentURL = strings.TrimSpace(p.AgentURL); p.AgentURL != "" {
		u, err := url.Parse(p.AgentURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return errors.New("the agent URL must start with http:// or https://")
		}
		if u.User != nil {
			return errors.New("don't put a password in the agent URL: save it as the agent's key")
		}
	}
	if p.Monitor != nil {
		p.Monitor.Service = strings.TrimSpace(p.Monitor.Service)
		p.Monitor.WebhookURL = strings.TrimSpace(p.Monitor.WebhookURL)
		if p.Monitor.WebhookURL != "" {
			u, err := url.Parse(p.Monitor.WebhookURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
				return errors.New("the webhook URL must start with http:// or https://")
			}
		}
		if p.Monitor.Service == "" && p.Monitor.WebhookURL == "" && len(p.Monitor.Checks) == 0 {
			p.Monitor = nil
		}
	}

	params := map[string]map[string]bool{}
	for i := range p.Tools {
		t := &p.Tools[i]
		t.Params, t.Responses = notNil(t.Params), notNil(t.Responses)
		if t.Name == "" {
			return fmt.Errorf("tool %d needs a name", i+1)
		}
		if !reName.MatchString(t.Name) {
			return fmt.Errorf("tool name %q: use letters, numbers, _ or -", t.Name)
		}
		if params[t.Name] != nil {
			return fmt.Errorf("two tools are called %s", t.Name)
		}
		names := map[string]bool{}
		params[t.Name] = names
		for j, a := range t.Params {
			if a.Name == "" {
				return fmt.Errorf("%s: parameter %d needs a name", t.Name, j+1)
			}
			if !reName.MatchString(a.Name) {
				return fmt.Errorf("%s: parameter name %q: use letters, numbers, _ or -", t.Name, a.Name)
			}
			if names[a.Name] {
				return fmt.Errorf("%s: two parameters are called %s", t.Name, a.Name)
			}
			if !slices.Contains(types, a.Type) {
				return fmt.Errorf("%s: parameter %s has an unknown type", t.Name, a.Name)
			}
			names[a.Name] = true
		}
		if len(t.Responses) == 0 && p.AgentURL == "" {
			return fmt.Errorf("%s needs at least one test response", t.Name)
		}
		for j := range t.Responses {
			var err error
			if t.Responses[j].When, err = conditions(t.Responses[j].When, names); err != nil {
				return fmt.Errorf("%s: %w", t.Name, err)
			}
		}
	}

	ids := map[string]int{}
	for i := range p.Cases {
		c := &p.Cases[i]
		c.Title = strings.TrimSpace(c.Title)
		if !reName.MatchString(c.ID) {
			return fmt.Errorf("case %d: id %q: use letters, numbers, _ or -", i+1, c.ID)
		}
		if n := ids[c.ID]; n > 0 {
			return fmt.Errorf("cases %d and %d have the same id", n, i+1)
		}
		ids[c.ID] = i + 1
		if c.Title == "" {
			return fmt.Errorf("case %d needs a title", i+1)
		}
		if strings.TrimSpace(c.Message) == "" {
			return fmt.Errorf("%s: write the message the agent receives", c.Title)
		}
		if len(c.History) > 0 {
			cleanHistory := make([]ChatMessage, 0, len(c.History))
			for j, h := range c.History {
				h.Role = strings.TrimSpace(strings.ToLower(h.Role))
				h.Content = strings.TrimSpace(h.Content)
				if h.Role != "user" && h.Role != "assistant" {
					return fmt.Errorf("%s: history turn %d role must be user or assistant", c.Title, j+1)
				}
				if h.Content == "" {
					return fmt.Errorf("%s: history turn %d needs content", c.Title, j+1)
				}
				cleanHistory = append(cleanHistory, h)
			}
			c.History = cleanHistory
		} else {
			c.History = nil
		}
		if len(c.Tags) > 0 {
			seen := map[string]bool{}
			cleanTags := make([]string, 0, len(c.Tags))
			for _, raw := range c.Tags {
				tag := strings.ToLower(strings.TrimSpace(raw))
				if tag == "" || seen[tag] {
					continue
				}
				if utf8.RuneCountInString(tag) > 32 {
					tag = string([]rune(tag)[:32])
				}
				seen[tag] = true
				cleanTags = append(cleanTags, tag)
				if len(cleanTags) >= 20 {
					break
				}
			}
			c.Tags = cleanTags
		} else {
			c.Tags = nil
		}
		if len(c.Checks) == 0 {
			return fmt.Errorf("%s needs at least one check", c.Title)
		}
		for j := range c.Checks {
			k := &c.Checks[j]
			switch k.Kind {
			case Called, CalledOnce, NotCalled:
				k.Text, k.Before, k.Max = "", "", 0
				if k.Tool == "" {
					return fmt.Errorf("%s: choose the tool for check %d", c.Title, j+1)
				}
				if params[k.Tool] == nil {
					return fmt.Errorf("%s: a check uses the tool %q, which doesn't exist", c.Title, k.Tool)
				}
				var err error
				if k.Args, err = conditions(k.Args, params[k.Tool]); err != nil {
					return fmt.Errorf("%s: %w", c.Title, err)
				}
			case CalledBefore:
				k.Text, k.Max = "", 0
				if k.Tool == "" || k.Before == "" {
					return fmt.Errorf("%s: choose both tools for check %d", c.Title, j+1)
				}
				if params[k.Tool] == nil {
					return fmt.Errorf("%s: a check uses the tool %q, which doesn't exist", c.Title, k.Tool)
				}
				if params[k.Before] == nil {
					return fmt.Errorf("%s: a check uses the tool %q, which doesn't exist", c.Title, k.Before)
				}
				if k.Tool == k.Before {
					return fmt.Errorf("%s: check %d must compare two different tools", c.Title, j+1)
				}
				var err error
				if k.Args, err = conditions(k.Args, params[k.Tool]); err != nil {
					return fmt.Errorf("%s: %w", c.Title, err)
				}
			case ReplyContains, ReplyExcludes:
				k.Tool, k.Before, k.Args, k.Max = "", "", nil, 0
				if k.Text = strings.TrimSpace(k.Text); k.Text == "" {
					return fmt.Errorf("%s: write the text to look for in the reply", c.Title)
				}
			case ReplyMatches:
				k.Tool, k.Before, k.Args, k.Max = "", "", nil, 0
				if k.Text = strings.TrimSpace(k.Text); k.Text == "" {
					return fmt.Errorf("%s: write a regular expression for check %d", c.Title, j+1)
				}
				if _, err := regexp.Compile(k.Text); err != nil {
					return fmt.Errorf("%s: check %d has an invalid regular expression: %v", c.Title, j+1, err)
				}
			case MaxSteps, MaxLatencyMs, MaxCostUSD:
				k.Tool, k.Before, k.Args, k.Text = "", "", nil, ""
				if k.Max <= 0 {
					return fmt.Errorf("%s: check %d needs a limit greater than zero", c.Title, j+1)
				}
			case Judge:
				k.Tool, k.Before, k.Args, k.Max = "", "", nil, 0
				if k.Text = strings.TrimSpace(k.Text); k.Text == "" {
					return fmt.Errorf("%s: write the grading criteria for check %d", c.Title, j+1)
				}
			case Replies:
				*k = Check{Kind: Replies}
			default:
				return fmt.Errorf("%s: unknown check %q", c.Title, k.Kind)
			}
		}
	}
	return nil
}

func conditions(in map[string]string, params map[string]bool) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range in {
		if strings.TrimSpace(v) == "" {
			continue
		}
		if !params[k] {
			return nil, fmt.Errorf("a condition uses the parameter %q, which doesn't exist", k)
		}
		out[k] = v
	}
	return out, nil
}

func notNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
