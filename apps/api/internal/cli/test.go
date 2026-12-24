package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/api"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
	"tracebench/internal/workspace"
	"tracebench/static"
)

func (a App) test(ctx context.Context, args []string) (err error) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	baselinePath, jsonPath, junitPath := fs.String("baseline", "", ""), fs.String("json", "", ""), fs.String("junit", "", "")
	agentURL, dbPath := fs.String("agent-url", "", ""), fs.String("db", "", "")
	filterFlag := fs.String("filter", "", "")
	modelsFlag := fs.String("models", "", "")
	publishFlag := fs.String("publish", "", "")
	shareFlag := fs.Bool("share", false, "")
	prCommentPath := fs.String("pr-comment", "", "")
	listFlag := fs.Bool("list", false, "")
	repeat := fs.Int("repeat", 1, "")
	rawPaths, done, err := a.parse(fs, testUsage, args)
	if err != nil || done {
		return err
	}
	paths, err := resolveTestPaths(rawPaths)
	if err != nil {
		return err
	}
	if *repeat < 1 || *repeat > 10 {
		return misused("--repeat must be from 1 to 10")
	}
	filters := parseFilters(*filterFlag)

	// Everything that can be wrong is checked before spending on a model.
	var projects []project.Project
	from := map[string]string{} // project name to file
	totalCases := 0
	for _, path := range paths {
		p, err := load(path, *agentURL)
		if err != nil {
			return err
		}
		if from[p.Name] != "" {
			return misused("%s and %s are both called %q: results are told apart by that name", from[p.Name], path, p.Name)
		}
		from[p.Name] = path
		if len(filters) > 0 {
			p.Cases = filterCases(p.Cases, filters)
			if len(p.Cases) == 0 {
				continue
			}
		}
		totalCases += len(p.Cases)
		projects = append(projects, p)
	}
	if len(filters) > 0 && totalCases == 0 {
		return misused("no tests matched --filter %q", *filterFlag)
	}
	if *listFlag {
		for i, p := range projects {
			if i > 0 {
				fmt.Fprintln(a.Stdout)
			}
			fmt.Fprintf(a.Stdout, "%s (%s)\n", oneLine(p.Name), filepath.ToSlash(from[p.Name]))
			for _, c := range p.Cases {
				fmt.Fprintf(a.Stdout, "  %s  %s\n", c.ID, oneLine(c.Title))
			}
		}
		return nil
	}
	var base *results
	if *baselinePath != "" {
		if base, err = readBaseline(*baselinePath); err != nil {
			return err
		}
	}
	var publishURL string
	if *publishFlag != "" {
		if publishURL, err = validatePublishURL(*publishFlag); err != nil {
			return err
		}
	} else if *shareFlag {
		return misused("--share requires --publish URL")
	}
	for _, path := range []string{*jsonPath, *junitPath, *prCommentPath} {
		if path == "" || (path == "-" && path == *jsonPath) {
			continue
		}
		if path == "-" {
			if path == *junitPath {
				return misused("--junit needs a file name")
			}
			continue
		}
		if info, err := os.Stat(filepath.Dir(path)); err != nil || !info.IsDir() {
			return misused("can't save %s: the folder %s doesn't exist", path, filepath.Dir(path))
		}
	}

	models, err := a.resolveModels(ctx, parseModelList(*modelsFlag), projects)
	if err != nil {
		return err
	}
	db := *dbPath
	if db == "" {
		dir, err := os.MkdirTemp("", "tracebench-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		db = filepath.Join(dir, "runs.db")
	}
	st, err := store.Open(db, "")
	if err != nil {
		return broken("can't open %s: %w", db, err)
	}
	defer st.Close()

	text := a.Stdout
	if *jsonPath == "-" {
		text = a.Stderr
	}
	// The API logs failures that are also in its answers.
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	out := results{Version: resultsVersion}
	multiModel := len(models) > 1
	var runMeta *store.RunMeta
	if publishURL != "" || *prCommentPath != "" {
		runMeta = detectRunMeta(a.Getenv)
	}
	printed := 0
	for _, p := range projects {
		p.ID, p.CreatedAt = agent.NewID(6), time.Now().UnixMilli()
		if _, err := st.AddProject(ctx, p); err != nil {
			return err
		}
		var perModel []projectResult
		for _, m := range models {
			srv, err := api.New(ctx, st, m, static.Dist(), project.English)
			if err != nil {
				return err
			}
			v, err := runProject(ctx, srv.Handler(), p, a.Getenv("AGENT_KEY"), *repeat)
			if err != nil {
				if ctx.Err() == nil && errors.Is(err, errServer) {
					_, _ = a.Stderr.Write(logged.Bytes())
				}
				return broken("%s: %w", from[p.Name], err)
			}
			r := summarize(p, v)
			if publishURL != "" {
				fullTraces, terr := collectVersionTraces(ctx, st, p.ID, v.ID)
				if terr != nil {
					return broken("can't read traces to publish: %w", terr)
				}
				pub, perr := publishRun(ctx, publishURL, a.Getenv("TRACEBENCH_TOKEN"), p, fullTraces, runMeta, *shareFlag)
				if perr != nil {
					return perr
				}
				r.ReportURL = publishURL + pub.URL
				if pub.ShareURL != "" {
					r.ShareURL = publishURL + pub.ShareURL
				}
			}
			notes := r.compare(base, len(filters) > 0)
			if *repeat > 1 && p.AgentURL == "" && m.Simulated() {
				notes = append(notes, "the simulated model always answers the same, so repeating its tests proves nothing")
			}
			if r.ShareURL != "" {
				notes = append(notes, "shared report: "+r.ShareURL)
			} else if r.ReportURL != "" {
				notes = append(notes, "published: "+r.ReportURL)
			}
			if printed > 0 {
				fmt.Fprintln(text)
			}
			printed++
			switch {
			case len(projects) > 1 && multiModel:
				fmt.Fprintf(text, "%s [%s]\n\n", oneLine(p.Name), oneLine(r.Model))
			case len(projects) > 1:
				fmt.Fprintf(text, "%s\n\n", oneLine(p.Name))
			case multiModel:
				fmt.Fprintf(text, "[%s]\n\n", oneLine(r.Model))
			}
			r.print(text, notes)
			out.Projects = append(out.Projects, r)
			perModel = append(perModel, r)
		}
		if multiModel {
			fmt.Fprintln(text)
			printModelComparison(text, p.Name, perModel)
		}
	}

	if err := save(*jsonPath, a.Stdout, out.writeJSON); err != nil {
		return err
	}
	if err := save(*junitPath, nil, out.writeJUnit); err != nil {
		return err
	}
	if *prCommentPath != "" {
		if err := save(*prCommentPath, a.Stdout, func(w io.Writer) error { return out.writeMarkdown(w, runMeta) }); err != nil {
			return err
		}
	}
	if out.failed() {
		return exitError{Failed, errors.New("tests failed")}
	}
	return nil
}

// resolveModels resolves --models if provided, or falls back to the single env model.
func (a App) resolveModels(ctx context.Context, names []string, projects []project.Project) ([]agent.Model, error) {
	if len(names) == 0 {
		m, err := a.model(ctx, projects)
		if err != nil {
			return nil, err
		}
		return []agent.Model{m}, nil
	}
	var needs *project.Project
	for i, p := range projects {
		if p.AgentURL == "" && (needs == nil || p.Example == "") {
			needs = &projects[i]
		}
	}
	out := make([]agent.Model, 0, len(names))
	for _, name := range names {
		var m agent.Model
		var err error
		if name == "sim-1" || name == (agent.SimModel{}).Name() {
			m = agent.SimModel{}
		} else if a.ModelByName != nil {
			m, err = a.ModelByName(ctx, name)
		} else {
			m, err = agent.NewModel(ctx, name)
		}
		if err != nil {
			return nil, exitError{Broken, err}
		}
		if m.Simulated() && needs != nil && needs.Example == "" {
			return nil, broken("%s needs a real model or your own agent: set MODEL, --models, or agentUrl in the file", needs.Name)
		}
		out = append(out, m)
	}
	return out, nil
}

func parseModelList(raw string) []string {
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		s := strings.TrimSpace(part)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// model returns the model of the environment, or the simulated one when every project
// has its own agent and no model will be asked anything.
func (a App) model(ctx context.Context, projects []project.Project) (agent.Model, error) {
	var needs *project.Project
	for i, p := range projects {
		if p.AgentURL == "" && (needs == nil || p.Example == "") {
			needs = &projects[i]
		}
	}
	if needs == nil {
		return agent.SimModel{}, nil
	}
	m, err := a.Model(ctx)
	if err != nil {
		return nil, exitError{Broken, err}
	}
	if m.Simulated() && needs.Example == "" {
		return nil, broken("%s needs a real model or your own agent: set MODEL, or agentUrl in the file", needs.Name)
	}
	return m, nil
}

var errServer = errors.New("something went wrong inside TraceBench")

// version is what the API says about a run of all the tests, by case.
type version struct {
	ID      int64                  `json:"id"`
	Results map[string]trace.Trace `json:"results"` // the attempt worth looking at
	Stats   map[string]struct {
		Passed, Total       int
		DurationMs, CostUSD float64
		TokensIn, TokensOut int
		CostUnknown         bool
	} `json:"stats"`
}

func collectVersionTraces(ctx context.Context, st *store.Store, projectID string, promptID int64) ([]*trace.Trace, error) {
	summaries, err := st.VersionTraces(ctx, projectID, promptID)
	if err != nil {
		return nil, err
	}
	out := make([]*trace.Trace, 0, len(summaries))
	for _, s := range summaries {
		full, err := st.Trace(ctx, s.ID)
		if err != nil {
			return nil, err
		}
		full.FillSetup()
		out = append(out, full)
	}
	return out, nil
}

// runProject runs the tests of a saved project through the API, exactly as the web
// page does.
func runProject(ctx context.Context, h http.Handler, p project.Project, key string, repeat int) (none version, err error) {
	path := "/api/projects/" + p.ID
	if p.AgentURL != "" && key != "" {
		if err := call(ctx, h, "PUT", path+"/agent-key", map[string]string{"key": key}, nil); err != nil {
			return none, fmt.Errorf("AGENT_KEY: %w", err)
		}
		// With --db the file outlives this command, and the key must not.
		defer call(context.WithoutCancel(ctx), h, "PUT", path+"/agent-key", map[string]string{"key": ""}, nil)
	}

	finished := make(chan error, 1)
	go func() {
		finished <- call(ctx, h, "POST", path+"/versions", map[string]any{"text": p.Prompt, "repeats": repeat}, nil)
	}()
	select {
	case err = <-finished:
	case <-ctx.Done():
		// A run outlives whoever asked for it, so it has to be stopped by name.
		_ = call(context.WithoutCancel(ctx), h, "DELETE", path+"/run", struct{}{}, nil)
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
		}
		err = ctx.Err()
	}
	if err != nil {
		return none, err
	}

	var bench struct{ Versions []version }
	if err := call(ctx, h, "GET", path, nil, &bench); err != nil {
		return none, err
	}
	if len(bench.Versions) == 0 {
		return none, errServer
	}
	v := bench.Versions[len(bench.Versions)-1]
	for _, c := range p.Cases {
		if _, ok := v.Results[c.ID]; !ok {
			return none, fmt.Errorf("%s has no result", c.Title)
		}
	}
	return v, nil
}

// answer collects a response of the API in memory.
type answer struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (a *answer) Header() http.Header         { return a.header }
func (a *answer) WriteHeader(code int)        { a.code = code }
func (a *answer) Write(b []byte) (int, error) { return a.body.Write(b) }

func call(ctx context.Context, h http.Handler, method, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	w := &answer{header: http.Header{}, code: http.StatusOK}
	h.ServeHTTP(w, r)
	if w.code == http.StatusInternalServerError {
		return errServer
	}
	return readAnswer(w.code, w.body.Bytes(), out)
}

// readAnswer decodes what the API answered, or returns the error it explains.
func readAnswer(code int, body []byte, out any) error {
	if code != http.StatusOK {
		var e struct{ Error string }
		if json.Unmarshal(body, &e) != nil || e.Error == "" {
			e.Error = fmt.Sprintf("the server answered %d", code)
		}
		return errors.New(e.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

// save writes to path, to stdout when it is "-", or nowhere when it is empty.
func save(path string, stdout io.Writer, write func(io.Writer) error) error {
	switch path {
	case "":
		return nil
	case "-":
		return write(stdout)
	}
	var b bytes.Buffer
	if err := write(&b); err != nil {
		return err
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		return broken("can't save the results: %w", err)
	}
	return nil
}

// resolveTestPaths expands directories into discovered *.tracebench.json files, and
// auto-discovers from the current directory when no paths were given. Explicit files
// are passed through as-is so missing-file and duplicate errors report exact paths.
func resolveTestPaths(raw []string) ([]string, error) {
	if len(raw) == 0 {
		found, err := workspace.Discover(".")
		if err != nil {
			return nil, broken("can't scan for project files: %w", err)
		}
		if len(found) == 0 {
			return nil, misused("no *%s files found in this folder: pass a file or run \"tracebench init\"", workspace.FileSuffix)
		}
		return found, nil
	}
	var out []string
	for _, p := range raw {
		info, err := os.Stat(p)
		if err == nil && info.IsDir() {
			found, err := workspace.Discover(p)
			if err != nil {
				return nil, broken("can't scan %s: %w", p, err)
			}
			if len(found) == 0 {
				return nil, misused("%s has no *%s files", p, workspace.FileSuffix)
			}
			out = append(out, found...)
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func parseFilters(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(project.Fold(part)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func filterCases(cases []project.Case, filters []string) []project.Case {
	var out []project.Case
	for _, c := range cases {
		id := project.Fold(c.ID)
		title := project.Fold(c.Title)
		for _, f := range filters {
			if strings.Contains(id, f) || strings.Contains(title, f) {
				out = append(out, c)
				break
			}
		}
	}
	return out
}
