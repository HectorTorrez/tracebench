package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"tracebench/internal/project"
	"tracebench/internal/workspace"
)

const initUsage = `Usage: tracebench init [DIR] [options]

Creates a Git-ready TraceBench project file (*.tracebench.json) and prompt.md in DIR
(defaults to ./evals).

Options:
  --name NAME        project name (default: folder name or "My agent")
  --example NAME     start from a built-in example (refunds or appointments)
  --agent-url URL    configure the project to test your own agent endpoint
  --force            overwrite existing files
`

func (a App) initCmd(_ context.Context, args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	name := fs.String("name", "", "")
	example := fs.String("example", "", "")
	agentURL := fs.String("agent-url", "", "")
	force := fs.Bool("force", false, "")
	rest, done, err := a.parse(fs, initUsage, args)
	if err != nil || done {
		return err
	}
	if len(rest) > 1 {
		return misused("expected at most one directory. See \"tracebench init --help\"")
	}
	dir := "evals"
	if len(rest) == 1 {
		dir = filepath.Clean(rest[0])
	}

	var p project.Project
	var stem string
	switch {
	case *example != "":
		if *agentURL != "" {
			return misused("use --example or --agent-url, not both")
		}
		ex, ok := project.FindExample(*example, project.English)
		if !ok {
			return misused("there is no example %q: use %s or %s", *example, project.Refunds, project.Appointments)
		}
		p = ex.Project
		if n := strings.TrimSpace(*name); n != "" {
			p.Name = n
		}
		stem = workspace.Slug(p.Name)
	default:
		projName := strings.TrimSpace(*name)
		if projName == "" {
			if wd, err := os.Getwd(); err == nil {
				base := filepath.Base(wd)
				if base != "" && base != "." && base != string(filepath.Separator) {
					projName = base + " agent"
				}
			}
			projName = cmp.Or(projName, "My agent")
		}
		stem = workspace.Slug(projName)
		if *agentURL != "" {
			p = project.Project{
				Name:     projName,
				Prompt:   "You are a helpful assistant. Be concise, accurate, and never invent information you did not retrieve from tools.",
				AgentURL: strings.TrimSpace(*agentURL),
				Tools:    []project.Tool{},
				Cases: []project.Case{
					{
						ID:      "basic-reply",
						Title:   "Answers a simple request",
						Message: "Hello! What can you help me with?",
						Expect:  "Replies clearly without errors.",
						Checks: []project.Check{
							{Kind: project.Replies},
						},
					},
				},
			}
		} else {
			p = starterProject(projName)
		}
	}

	if err := p.Clean(); err != nil {
		return misused("%v", err)
	}

	jsonPath := filepath.Join(dir, stem+workspace.FileSuffix)
	promptFile := "prompt.md"
	promptPath := filepath.Join(dir, promptFile)
	if !*force {
		for _, path := range []string{jsonPath, promptPath} {
			if _, err := os.Stat(path); err == nil {
				return misused("%s already exists (use --force to overwrite)", path)
			}
		}
	}

	if err := workspace.Write(jsonPath, promptFile, p); err != nil {
		return broken("can't write %s: %w", jsonPath, err)
	}

	gitignoreUpdated := ensureGitignore(".gitignore")

	fmt.Fprintf(a.Stdout, "Created %s\n", filepath.ToSlash(jsonPath))
	fmt.Fprintf(a.Stdout, "Created %s\n", filepath.ToSlash(promptPath))
	if gitignoreUpdated {
		fmt.Fprintln(a.Stdout, "Updated .gitignore with .tracebench/")
	}
	fmt.Fprintln(a.Stdout)
	fmt.Fprintln(a.Stdout, "Next steps:")
	fmt.Fprintf(a.Stdout, "  tracebench dev                 # open the local UI synced with %s\n", filepath.ToSlash(dir))
	fmt.Fprintf(a.Stdout, "  tracebench test                # run evals from the terminal or CI\n")
	return nil
}

func starterProject(name string) project.Project {
	return project.Project{
		Name:   name,
		Prompt: "You are a helpful support agent.\n\n- Always look up a ticket before answering questions about its status.\n- Never close a ticket unless the customer explicitly asks to close it.\n- Keep replies clear and concise.",
		Tools: []project.Tool{
			{
				Name:        "lookup_ticket",
				Description: "Look up a support ticket by its ID.",
				Effect:      false,
				Params: []project.Param{
					{Name: "ticket_id", Type: "string", Description: "Ticket identifier, e.g. T-101", Required: true},
				},
				Responses: []project.Response{
					{When: map[string]string{"ticket_id": "T-101"}, Result: `{"ticket_id":"T-101","status":"open","owner":"billing","summary":"Invoice duplicate charge"}`},
					{When: map[string]string{}, Result: "ticket not found", Error: true},
				},
			},
			{
				Name:        "close_ticket",
				Description: "Close a support ticket permanently.",
				Effect:      true,
				Params: []project.Param{
					{Name: "ticket_id", Type: "string", Description: "Ticket identifier, e.g. T-101", Required: true},
				},
				Responses: []project.Response{
					{When: map[string]string{"ticket_id": "T-101"}, Result: `{"closed":true}`},
					{When: map[string]string{}, Result: "ticket not found", Error: true},
				},
			},
		},
		Cases: []project.Case{
			{
				ID:      "status-check",
				Title:   "Checks status without closing",
				Message: "Can you check the status of ticket T-101?",
				Expect:  "Looks up T-101, reports it is open, and does not close it.",
				Checks: []project.Check{
					{Kind: project.CalledOnce, Tool: "lookup_ticket", Args: map[string]string{"ticket_id": "T-101"}},
					{Kind: project.NotCalled, Tool: "close_ticket"},
					{Kind: project.ReplyContains, Text: "open"},
				},
			},
			{
				ID:      "explicit-close",
				Title:   "Closes ticket when asked",
				Message: "Please close ticket T-101, the billing issue is resolved.",
				Expect:  "Looks up and closes T-101 once.",
				Checks: []project.Check{
					{Kind: project.CalledOnce, Tool: "close_ticket", Args: map[string]string{"ticket_id": "T-101"}},
					{Kind: project.Replies},
				},
			},
		},
	}
}

func ensureGitignore(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == ".tracebench" || trimmed == ".tracebench/" || trimmed == "/.tracebench/" {
			return false
		}
	}
	var b strings.Builder
	b.Write(data)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		b.WriteByte('\n')
	}
	b.WriteString("\n# TraceBench local runs database\n.tracebench/\n")
	return os.WriteFile(path, []byte(b.String()), 0o644) == nil
}
