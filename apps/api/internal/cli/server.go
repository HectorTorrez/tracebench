package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"tracebench/internal/project"
)

// server is a running TraceBench.
type server struct {
	url    string
	client http.Client
}

func newServer(base string) (*server, error) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, misused("--server must be a URL like %s", defaultServer)
	}
	// Importing an example runs it, which takes a while with a real model.
	return &server{strings.TrimRight(base, "/"), http.Client{Timeout: 5 * time.Minute}}, nil
}

func (s *server) call(ctx context.Context, method, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, method, s.url+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	res, err := s.client.Do(r)
	if err != nil {
		return broken("can't reach TraceBench at %s: start it, or set --server", s.url)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return broken("the answer from %s was cut off", s.url)
	}
	if res.StatusCode == http.StatusUnauthorized {
		return broken("%s has accounts, which only work in a browser", s.url)
	}
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		return broken("%s doesn't look like TraceBench", s.url)
	}
	return readAnswer(res.StatusCode, data, out)
}

func (a App) export(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	base := fs.String("server", defaultServer, "")
	names, done, err := a.parse(fs, exportUsage, args)
	if err != nil || done {
		return err
	}
	if len(names) != 1 {
		return misused("say one project, by its id or name. See \"tracebench export --help\"")
	}
	s, err := newServer(*base)
	if err != nil {
		return err
	}
	var all []struct{ ID, Name string }
	if err := s.call(ctx, "GET", "/api/projects", nil, &all); err != nil {
		return err
	}
	var ids []string
	for _, p := range all {
		if p.ID == names[0] {
			ids = []string{p.ID}
			break
		}
		if p.Name == names[0] {
			ids = append(ids, p.ID)
		}
	}
	switch {
	case len(ids) == 0:
		return misused("there is no project %q in %s", names[0], s.url)
	case len(ids) > 1:
		return misused("%d projects are called %q: use an id, %s", len(ids), names[0], strings.Join(ids, " or "))
	}
	var bench struct {
		Project     project.Project
		HasAgentKey bool
	}
	if err := s.call(ctx, "GET", "/api/projects/"+url.PathEscape(ids[0]), nil, &bench); err != nil {
		return err
	}
	p := bench.Project
	for i := range p.Cases {
		p.Cases[i].TraceID = ""
	}
	if bench.HasAgentKey {
		fmt.Fprintln(a.Stderr, "note: the agent's key is not in the file: set AGENT_KEY when you run the tests")
	}
	return encode(a.Stdout, file{Version: fileVersion, Name: p.Name, Example: p.Example, Prompt: p.Prompt, AgentURL: p.AgentURL, Tools: p.Tools, Cases: p.Cases})
}

func (a App) importFiles(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	base := fs.String("server", defaultServer, "")
	paths, done, err := a.parse(fs, importUsage, args)
	if err != nil || done {
		return err
	}
	if len(paths) == 0 {
		return misused("which file? See \"tracebench import --help\"")
	}
	s, err := newServer(*base)
	if err != nil {
		return err
	}
	var projects []project.Project
	for _, path := range paths {
		p, err := load(path, "")
		if err != nil {
			return err
		}
		projects = append(projects, p)
	}
	for i, p := range projects {
		saved, err := s.create(ctx, p)
		if err != nil {
			return fmt.Errorf("%s: %w", paths[i], err)
		}
		fmt.Fprintf(a.Stdout, "%s: %s/projects/%s\n", oneLine(p.Name), s.url, saved.ID)
		if saved.Prompt != p.Prompt {
			fmt.Fprintf(a.Stderr, "note: the file has no prompt, so the project starts with %q\n", saved.Prompt)
		}
	}
	return nil
}

// create adds a project in two steps, because the API makes an empty one or a copy of
// an example.
func (s *server) create(ctx context.Context, p project.Project) (saved project.Project, err error) {
	if err := s.call(ctx, "POST", "/api/projects", map[string]string{"name": p.Name, "example": p.Example}, &saved); err != nil {
		return saved, err
	}
	path := "/api/projects/" + url.PathEscape(saved.ID)
	if err := s.call(ctx, "PUT", path, p, &saved); err != nil {
		// Don't leave half a project behind, even after Ctrl-C.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.call(cleanup, "DELETE", path, struct{}{}, nil)
		return saved, err
	}
	return saved, nil
}
