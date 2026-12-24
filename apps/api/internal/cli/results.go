package cli

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"

	"tracebench/internal/project"
)

const resultsVersion = 1

// results is what --json writes and --baseline reads.
type results struct {
	Version  int             `json:"version"`
	Projects []projectResult `json:"projects"`
}

type projectResult struct {
	Project   string       `json:"project"`
	Model     string       `json:"model"`
	Passed    int          `json:"passed"`
	Failed    int          `json:"failed"`
	ReportURL string       `json:"reportUrl,omitempty"`
	ShareURL  string       `json:"shareUrl,omitempty"`
	Cases     []caseResult `json:"cases"`
}

type caseResult struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Pass  bool   `json:"pass"` // every attempt did
	// Results saved before tests could repeat don't have these: Attempts is 0.
	Attempts       int  `json:"attempts"`
	AttemptsPassed int  `json:"attemptsPassed"`
	Unstable       bool `json:"unstable,omitempty"` // only some attempts passed
	// Regressed is only known with a baseline: the test fails, and it passed there or
	// is new.
	Regressed *bool `json:"regressed,omitempty"`
	// What all the attempts took together.
	DurationMs  float64 `json:"durationMs"`
	TokensIn    int     `json:"tokensIn"`
	TokensOut   int     `json:"tokensOut"`
	CostUSD     float64 `json:"costUsd"`
	CostUnknown bool    `json:"costUnknown,omitempty"` // CostUSD leaves something out
	// The first attempt that failed, or else the first.
	TraceID string        `json:"traceId"`
	Checks  []checkResult `json:"checks"`
}

// attempts says how the attempts went, or nothing when there was only one.
func (c caseResult) attempts() string {
	if c.Attempts < 2 {
		return ""
	}
	text := fmt.Sprintf("%d of %d passed", c.AttemptsPassed, c.Attempts)
	if c.Unstable {
		text += ", unstable"
	}
	return text
}

type checkResult struct {
	Label string `json:"label"`
	Pass  bool   `json:"pass"`
	Got   string `json:"got"`
}

func summarize(p project.Project, v version) projectResult {
	r := projectResult{Project: p.Name}
	for _, c := range p.Cases {
		t, s := v.Results[c.ID], v.Stats[c.ID]
		r.Model = t.Model
		out := caseResult{ID: c.ID, Title: c.Title, Pass: s.Passed == s.Total, Attempts: s.Total, AttemptsPassed: s.Passed,
			Unstable: s.Passed > 0 && s.Passed < s.Total, DurationMs: s.DurationMs, TokensIn: s.TokensIn, TokensOut: s.TokensOut,
			CostUSD: s.CostUSD, CostUnknown: s.CostUnknown, TraceID: t.ID, Checks: []checkResult{}}
		for _, k := range t.Checks {
			out.Checks = append(out.Checks, checkResult{k.Label, k.Pass, k.Got})
		}
		if out.Pass {
			r.Passed++
		} else {
			r.Failed++
		}
		r.Cases = append(r.Cases, out)
	}
	return r
}

func readBaseline(path string) (*results, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, misused("can't read the baseline: %w", err)
	}
	var b results
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, misused("%s: %w", path, describe(err, data))
	}
	if b.Projects == nil {
		return nil, misused("%s has no results: save a baseline with --json", path)
	}
	if b.Version != resultsVersion {
		return nil, misused("%s: this TraceBench reads version %d of the results, not %d", path, resultsVersion, b.Version)
	}
	return &b, nil
}

// compare marks what regressed. Only tests that passed every attempt in the baseline, or
// aren't in it, can. The notes say what makes the comparison less obvious; they never change it.
func (r *projectResult) compare(base *results, filtered bool) (notes []string) {
	if base == nil {
		return nil
	}
	before := map[string]caseResult{}
	found := false
	for _, b := range base.Projects {
		if b.Project != r.Project {
			continue
		}
		found = true
		for _, c := range b.Cases {
			before[c.ID] = c
		}
		// An agent's name is its address, which changes with each deployment.
		if b.Model != r.Model && !(isAgent(b.Model) && isAgent(r.Model)) {
			notes = append(notes, fmt.Sprintf("the baseline used %s and this run %s, so a difference may come from the model", b.Model, r.Model))
		}
	}
	if !found {
		notes = append(notes, fmt.Sprintf("the baseline has no project called %q, so all its tests count as new", r.Project))
	}
	for _, c := range r.Cases {
		if old, known := before[c.ID]; known && max(old.Attempts, 1) < c.Attempts {
			notes = append(notes, "the baseline ran each test fewer times, so a test that regressed may have been unstable already")
			break
		}
	}
	var added []caseResult
	for i := range r.Cases {
		c := &r.Cases[i]
		old, known := before[c.ID]
		regressed := !c.Pass && (!known || old.Pass)
		c.Regressed = &regressed
		if !known {
			added = append(added, *c)
		}
		delete(before, c.ID)
	}
	if filtered {
		return notes
	}
	// What is left was removed, or renamed if a new test has its title.
	for _, b := range base.Projects {
		if b.Project != r.Project {
			continue
		}
		for _, old := range b.Cases {
			if _, missing := before[old.ID]; !missing {
				continue
			}
			note := fmt.Sprintf("%q (%s) is in the baseline but no longer in the file", old.Title, old.ID)
			for _, c := range added {
				if c.Title == old.Title {
					note = fmt.Sprintf("%q changed its id from %s to %s, so it counts as new", c.Title, old.ID, c.ID)
				}
			}
			notes = append(notes, note)
		}
	}
	return notes
}

func isAgent(model string) bool { return strings.HasPrefix(model, "agent at ") }

// fails reports whether the test should fail the build.
func (c caseResult) fails() bool {
	if c.Regressed != nil {
		return *c.Regressed
	}
	return !c.Pass
}

func (r projectResult) failures() (n int) {
	for _, c := range r.Cases {
		if c.fails() {
			n++
		}
	}
	return n
}

func (r results) failed() bool {
	for _, p := range r.Projects {
		if p.failures() > 0 {
			return true
		}
	}
	return false
}

func (r projectResult) print(w io.Writer, notes []string) {
	cost, unknown := 0.0, false
	compared, unstable := false, 0
	for _, c := range r.Cases {
		cost += c.CostUSD
		unknown = unknown || c.CostUnknown
		compared = compared || c.Regressed != nil
		if c.Unstable {
			unstable++
		}
		word := "PASS "
		if c.fails() {
			word = "FAIL "
		} else if !c.Pass {
			word = "KNOWN"
		}
		title := oneLine(c.Title)
		if how := c.attempts(); how != "" {
			title += " (" + how + ")"
		}
		fmt.Fprintln(w, word, title)
		for _, k := range c.Checks {
			if !k.Pass {
				fmt.Fprintf(w, "        %s: %s\n", oneLine(k.Label), oneLine(k.Got))
			}
		}
	}
	fmt.Fprintln(w)
	for _, n := range notes {
		fmt.Fprintln(w, "note:", oneLine(n))
	}
	fmt.Fprintf(w, "%d of %d passed", r.Passed, len(r.Cases))
	if unstable > 0 {
		fmt.Fprintf(w, ", %d unstable", unstable)
	}
	if compared {
		fmt.Fprintf(w, ", %d regressed", r.failures())
	}
	fmt.Fprintf(w, "  model %s", oneLine(r.Model))
	switch {
	case unknown && cost > 0:
		fmt.Fprintf(w, "  at least $%.4f", cost)
	case !unknown:
		fmt.Fprintf(w, "  $%.4f", cost)
	}
	fmt.Fprintln(w)
}

func printModelComparison(w io.Writer, projectName string, runs []projectResult) {
	fmt.Fprintf(w, "Model comparison (%s):\n", oneLine(projectName))
	fmt.Fprintf(w, "  %-28s  %-8s  %-10s  %s\n", "MODEL", "PASS", "AVG TIME", "COST")
	for _, r := range runs {
		var dur, cost float64
		var attempts int
		unknown := false
		for _, c := range r.Cases {
			dur += c.DurationMs
			attempts += max(c.Attempts, 1)
			cost += c.CostUSD
			unknown = unknown || c.CostUnknown
		}
		avgMs := 0.0
		if attempts > 0 {
			avgMs = dur / float64(attempts)
		}
		timeStr := fmt.Sprintf("%.0f ms", avgMs)
		if avgMs >= 1000 {
			timeStr = fmt.Sprintf("%.2f s", avgMs/1000)
		}
		costStr := fmt.Sprintf("$%.4f", cost)
		if unknown && cost > 0 {
			costStr = fmt.Sprintf(">=$%.4f", cost)
		} else if unknown {
			costStr = "unknown"
		}
		passStr := fmt.Sprintf("%d/%d", r.Passed, len(r.Cases))
		fmt.Fprintf(w, "  %-28s  %-8s  %-10s  %s\n", oneLine(r.Model), passStr, timeStr, costStr)
	}
}

// oneLine keeps text written by an agent from adding lines or terminal codes to the
// output, which CI systems may read as commands.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, unicode.IsControl), " ")
}

func (r results) writeJSON(w io.Writer) error { return encode(w, r) }

type junitSuites struct {
	XMLName xml.Name     `xml:"testsuites"`
	Suites  []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name     string      `xml:"name,attr"`
	Tests    int         `xml:"tests,attr"`
	Failures int         `xml:"failures,attr"`
	Errors   int         `xml:"errors,attr"`
	Skipped  int         `xml:"skipped,attr"`
	Time     string      `xml:"time,attr"`
	Cases    []junitCase `xml:"testcase"`
}

type junitCase struct {
	Class      string          `xml:"classname,attr"`
	Name       string          `xml:"name,attr"`
	Time       string          `xml:"time,attr"`
	Properties []junitProperty `xml:"properties>property"`
	Failure    *junitMessage   `xml:"failure"`
	Skipped    *junitMessage   `xml:"skipped"`
}

type junitProperty struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

type junitMessage struct {
	Message string `xml:"message,attr"`
}

func (r results) writeJUnit(w io.Writer) error {
	seconds := func(ms float64) string { return fmt.Sprintf("%.3f", ms/1000) }
	var out junitSuites
	for _, p := range r.Projects {
		s := junitSuite{Name: p.Project, Tests: len(p.Cases), Failures: p.failures(), Skipped: p.Failed - p.failures()}
		total := 0.0
		for _, c := range p.Cases {
			total += c.DurationMs
			t := junitCase{Class: p.Project, Name: c.Title, Time: seconds(c.DurationMs)}
			how := c.attempts()
			if how != "" {
				t.Properties = []junitProperty{{"attempts", strconv.Itoa(c.Attempts)}, {"attemptsPassed", strconv.Itoa(c.AttemptsPassed)}}
			}
			if c.fails() {
				var why []string
				if how != "" {
					why = append(why, how)
				}
				for _, k := range c.Checks {
					if !k.Pass {
						why = append(why, k.Label+": "+k.Got)
					}
				}
				t.Failure = &junitMessage{strings.Join(why, "; ")}
			} else if !c.Pass {
				known := "known failure"
				if how != "" {
					known += ": " + how
				}
				t.Skipped = &junitMessage{known}
			}
			s.Cases = append(s.Cases, t)
		}
		s.Time = seconds(total)
		out.Suites = append(out.Suites, s)
	}
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(out); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}
