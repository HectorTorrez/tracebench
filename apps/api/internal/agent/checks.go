package agent

import (
	"fmt"
	"maps"
	"regexp"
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
	output string
	turnID string
	failed bool // it returned an error, so it changed nothing
}

type runMetrics struct {
	steps       int
	durationMs  float64
	costUSD     float64
	costUnknown bool
}

// evaluate scores a finished run. A failed check points at the model turn to blame.
func evaluate(s project.Setup, spans []trace.Span) []trace.Check {
	var calls []effect
	lastTurn, reply := "", ""
	var m runMetrics
	var maxEnd float64
	for _, sp := range spans {
		if sp.EndMs > maxEnd {
			maxEnd = sp.EndMs
		}
		if sp.Kind == trace.KindLLM {
			m.steps++
			m.costUSD += sp.CostUSD
			m.costUnknown = m.costUnknown || sp.CostUnknown
			var d Decision
			_ = decode(sp.Output, &d)
			lastTurn, reply = sp.ID, d.Reply
			continue
		}
		if sp.Kind == trace.KindAgent {
			if m.costUSD == 0 && sp.CostUSD > 0 {
				m.costUSD = sp.CostUSD
			}
			continue
		}
		if sp.Kind != trace.KindTool {
			continue
		}
		reply = ""
		c := effect{tool: sp.Name, output: sp.Output, turnID: lastTurn, failed: sp.Status != "ok"}
		_ = decode(sp.Input, &c.args)
		calls = append(calls, c)
	}
	if m.steps == 0 {
		m.steps = len(calls)
	}
	m.durationMs = maxEnd
	return scoreWithMetrics(s, calls, lastTurn, reply, m)
}

// score checks the calls and the final reply. lastTurn is the span to
// blame when nothing more precise is known.
func score(s project.Setup, calls []effect, lastTurn, reply string) []trace.Check {
	return scoreWithMetrics(s, calls, lastTurn, reply, runMetrics{steps: len(calls)})
}

func scoreWithMetrics(s project.Setup, calls []effect, lastTurn, reply string, m runMetrics) []trace.Check {
	out := make([]trace.Check, len(s.Case.Checks))
	for i, k := range s.Case.Checks {
		switch k.Kind {
		case project.Called, project.CalledOnce, project.NotCalled:
			out[i] = checkCalls(s, k, calls, lastTurn)
		case project.CalledBefore:
			out[i] = checkOrder(s, k, calls, lastTurn)
		case project.Replies:
			out[i] = trace.Check{Label: "Replies", Pass: reply != "", Got: "replied"}
		case project.ReplyContains:
			out[i] = trace.Check{Label: fmt.Sprintf("The reply mentions %q", k.Text), Got: "it does",
				Pass: project.Mentions(reply, k.Text)}
		case project.ReplyExcludes:
			out[i] = trace.Check{Label: fmt.Sprintf("The reply never mentions %q", k.Text), Got: "it doesn't",
				Pass: reply != "" && !project.Mentions(reply, k.Text)}
		case project.ReplyMatches:
			out[i] = checkRegex(k, reply, lastTurn)
		case project.MaxSteps:
			limit := int(k.Max)
			out[i] = trace.Check{
				Label: fmt.Sprintf("At most %d steps", limit),
				Pass:  m.steps <= limit,
				Got:   fmt.Sprintf("%d steps", m.steps),
			}
		case project.MaxLatencyMs:
			out[i] = trace.Check{
				Label: fmt.Sprintf("Finishes within %.0f ms", k.Max),
				Pass:  m.durationMs <= k.Max,
				Got:   fmt.Sprintf("%.0f ms", m.durationMs),
			}
		case project.MaxCostUSD:
			c := trace.Check{Label: fmt.Sprintf("Costs at most $%.4f", k.Max)}
			if m.costUnknown && m.costUSD == 0 {
				c.Pass, c.Got = false, "cost unknown"
			} else {
				c.Pass, c.Got = m.costUSD <= k.Max, fmt.Sprintf("$%.4f", m.costUSD)
			}
			out[i] = c
		case project.Judge:
			out[i] = trace.Check{
				Label: judgeLabel(k.Text),
				Pass:  false,
				Got:   "run the test to evaluate with judge",
			}
		}
		if c := &out[i]; !c.Pass && c.SpanID == "" {
			c.SpanID = lastTurn
			switch {
			case reply == "" && (k.Kind == project.Replies || k.Kind == project.ReplyContains || k.Kind == project.ReplyExcludes || k.Kind == project.ReplyMatches):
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

func judgeLabel(rubric string) string {
	r := []rune(strings.TrimSpace(rubric))
	if len(r) > 72 {
		return "Judge: " + string(r[:71]) + "…"
	}
	return "Judge: " + string(r)
}

func checkRegex(k project.Check, reply, lastTurn string) trace.Check {
	c := trace.Check{Label: fmt.Sprintf("The reply matches /%s/", k.Text)}
	re, err := regexp.Compile(k.Text)
	if err != nil {
		c.Pass, c.Got, c.SpanID = false, "invalid regular expression", lastTurn
		return c
	}
	if reply == "" {
		c.Pass, c.Got, c.SpanID = false, "no reply", lastTurn
		return c
	}
	if re.MatchString(reply) {
		c.Pass, c.Got = true, "matched"
	} else {
		c.Pass, c.Got, c.SpanID = false, "didn't match", lastTurn
	}
	return c
}

func checkOrder(s project.Setup, k project.Check, calls []effect, lastTurn string) trace.Check {
	tool, _ := s.Tool(k.Tool)
	want := map[string]any{}
	for name, v := range k.Args {
		want[name] = v
	}
	c := trace.Check{Label: fmt.Sprintf("Calls %s%s before %s", k.Tool, with(want), k.Before)}
	firstA, firstB := -1, -1
	for i, call := range calls {
		if call.failed {
			continue
		}
		if firstA < 0 && call.tool == k.Tool && tool.Match(k.Args, call.args) {
			firstA = i
		}
		if firstB < 0 && call.tool == k.Before {
			firstB = i
		}
	}
	switch {
	case firstA < 0 && firstB < 0:
		c.Got, c.SpanID = fmt.Sprintf("neither %s nor %s was called", k.Tool, k.Before), lastTurn
	case firstA < 0:
		c.Got, c.SpanID = fmt.Sprintf("%s was not called", k.Tool), calls[firstB].turnID
	case firstB < 0:
		c.Got, c.SpanID = fmt.Sprintf("%s was not called", k.Before), lastTurn
	case firstA < firstB:
		c.Pass, c.Got = true, fmt.Sprintf("called %s before %s", k.Tool, k.Before)
	default:
		c.Got, c.SpanID = fmt.Sprintf("%s was called before %s", k.Before, k.Tool), calls[firstB].turnID
	}
	return c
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
