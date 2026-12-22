package agent

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"tracebench/internal/project"
	"tracebench/internal/trace"
)

// effect is a tool call, with the span to blame if it was wrong: the model turn that
// asked for it or, when that is unknown, the call itself.
type effect struct {
	tool   string
	args   map[string]any
	turnID string
	failed bool // it returned an error, so it changed nothing
}

// evaluate scores a finished run. A failed check points at the model turn to blame.
func evaluate(s project.Setup, spans []trace.Span) []trace.Check {
	var calls []effect
	lastTurn, reply := "", ""
	for _, sp := range spans {
		if sp.Kind == trace.KindLLM {
			var d Decision
			_ = decode(sp.Output, &d)
			lastTurn, reply = sp.ID, d.Reply
			continue
		}
		reply = ""
		c := effect{tool: sp.Name, turnID: lastTurn, failed: sp.Status != "ok"}
		_ = decode(sp.Input, &c.args)
		calls = append(calls, c)
	}

	return score(s, calls, lastTurn, reply)
}

// score checks the calls and the final reply. lastTurn is the span to
// blame when nothing more precise is known.
func score(s project.Setup, calls []effect, lastTurn, reply string) []trace.Check {
	out := make([]trace.Check, len(s.Case.Checks))
	for i, k := range s.Case.Checks {
		switch k.Kind {
		case project.Called, project.CalledOnce, project.NotCalled:
			out[i] = checkCalls(s, k, calls, lastTurn)
		case project.Replies:
			out[i] = trace.Check{Label: "Replies", Pass: reply != "", Got: "replied"}
		case project.ReplyContains:
			out[i] = trace.Check{Label: fmt.Sprintf("The reply mentions %q", k.Text), Got: "it does",
				Pass: project.Mentions(reply, k.Text)}
		case project.ReplyExcludes:
			out[i] = trace.Check{Label: fmt.Sprintf("The reply never mentions %q", k.Text), Got: "it doesn't",
				Pass: reply != "" && !project.Mentions(reply, k.Text)}
		}
		if c := &out[i]; !c.Pass && c.SpanID == "" {
			c.SpanID = lastTurn
			switch {
			case reply == "":
				c.Got = "no reply"
			case k.Kind == project.ReplyContains:
				c.Got = "it doesn't"
			case k.Kind == project.ReplyExcludes:
				c.Got = "it does"
			}
		}
	}
	return out
}

// checkCalls looks for calls that worked, because one that returned an error changed
// nothing. "Never calls" counts those too: the agent tried, and the error may only come
// from a missing test response.
func checkCalls(s project.Setup, k project.Check, calls []effect, lastTurn string) trace.Check {
	tool, _ := s.Tool(k.Tool)
	var same, matching, tried []effect
	other := lastTurn // the last turn that changed something with another tool
	for _, c := range calls {
		if c.tool != k.Tool {
			if t, _ := s.Tool(c.tool); t.Effect && !c.failed {
				other = c.turnID
			}
			continue
		}
		if c.failed && k.Kind != project.NotCalled {
			tried = append(tried, c)
			continue
		}
		same = append(same, c)
		if tool.Match(k.Args, c.args) {
			matching = append(matching, c)
		}
	}

	c := trace.Check{Got: "not called"}
	shown := same
	if k.Kind == project.NotCalled && len(matching) > 0 {
		shown = matching
	}
	if n := len(shown); n == 1 {
		c.Got = "called" + with(shown[0].args)
	} else if n > 1 {
		c.Got = fmt.Sprintf("called %d times", n)
	} else if len(tried) > 0 {
		c.Got = "the call failed"
	}
	want := map[string]any{}
	for name, v := range k.Args {
		want[name] = v
	}
	switch k.Kind {
	case project.Called:
		c.Label, c.Pass = "Calls "+k.Tool+with(want), len(matching) > 0
	case project.CalledOnce:
		c.Label, c.Pass = "Calls "+k.Tool+" once"+with(want), len(matching) == 1 && len(same) == expected(s, k.Tool, same)
	case project.NotCalled:
		c.Label, c.Pass = "Never calls "+k.Tool+with(want), len(matching) == 0
		// A condition that no number can meet would let any call pass.
		for _, name := range slices.Sorted(maps.Keys(k.Args)) {
			if _, ok := project.ParseNumber(k.Args[name]); c.Pass && len(same) > 0 && !ok && tool.NumberParam(name) {
				c.Pass, c.Got, c.SpanID = false, fmt.Sprintf("the condition %q is not a number", k.Args[name]), same[0].turnID
			}
		}
	}
	switch {
	case c.Pass, c.SpanID != "":
	case k.Kind == project.NotCalled:
		c.SpanID = matching[0].turnID
	case len(same) > 0:
		c.SpanID = same[len(same)-1].turnID
	case len(tried) > 0:
		c.SpanID = tried[len(tried)-1].turnID
	default:
		c.SpanID = other
	}
	return c
}

// expected counts the calls that some "exactly once" check of the case describes, so that
// refunding two orders once each passes a check for each, and a third refund passes none.
func expected(s project.Setup, name string, calls []effect) (n int) {
	tool, _ := s.Tool(name)
	for _, c := range calls {
		if slices.ContainsFunc(s.Case.Checks, func(k project.Check) bool {
			return k.Kind == project.CalledOnce && k.Tool == name && tool.Match(k.Args, c.args)
		}) {
			n++
		}
	}
	return n
}

func with(args map[string]any) string {
	if len(args) == 0 {
		return ""
	}
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(args)) {
		parts = append(parts, fmt.Sprintf("%s %v", k, args[k]))
	}
	return " with " + strings.Join(parts, ", ")
}
