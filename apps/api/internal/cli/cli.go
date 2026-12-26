// Package cli is TraceBench in a terminal: it runs project files kept in git and
// moves them to and from a running server.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"tracebench/internal/agent"
)

// Exit codes. Failed and Broken differ so that CI can retry an outage without hiding
// a test that fails.
const (
	OK          = 0
	Failed      = 1   // a test failed or regressed
	Misused     = 2   // wrong flags or an invalid file; nothing ran
	Broken      = 3   // the tests couldn't run or the results couldn't be saved
	Interrupted = 130 // Ctrl-C, as shells report it
)

const usage = `TraceBench runs the tests of an AI agent and shows what a prompt change breaks.

Usage:
  tracebench                      start the server and its web page
  tracebench init [DIR]           create a Git-ready project file and prompt.md
  tracebench dev [FILE|DIR...]    start the local UI synced with project files in git
  tracebench test [FILE|DIR...]   run the tests of project files (auto-discovers *.tracebench.json)
  tracebench export PROJECT       print a project of a running server as a file
  tracebench import FILE...       create projects in a running server from files
  tracebench connect [URL]        let a server with accounts use your Claude or ChatGPT plan
  tracebench help | version

Run "tracebench <command> --help" for the options of a command.

Exit codes: 0 passed, 1 a test failed, 2 wrong options or files, 3 couldn't run.
`

const testUsage = `Usage: tracebench test [FILE|DIR...] [options]

Runs every test of the project files and exits with 1 if one fails. With no files
given, discovers *.tracebench.json in the current directory. It needs no server:
runs are kept in a temporary database, unless you choose one with --db.

Options:
  --filter PATTERN  only run cases whose id or title matches PATTERN (comma-separated)
  --list            list discovered project files and matching cases without running
  --models LIST     run against multiple models side by side (comma-separated, e.g.
                    claude-sonnet-5-6,openai/gpt-4.1-mini)
  --publish URL     publish runs and traces to a TraceBench server (uses TRACEBENCH_TOKEN)
  --share           with --publish, create a public read-only share link for each run
  --pr-comment FILE write a Markdown summary suitable for GitHub PR comments
  --baseline FILE   results of an earlier run, saved with --json. Only tests that
                    passed every run there, or are new, can fail
  --json FILE       save the results as JSON; - prints them, and the text goes to stderr
  --junit FILE      save the results as JUnit XML
  --repeat N        run each test N times, up to 10. It passes only if every run does,
                    and is unstable if only some do
  --agent-url URL   use this agent instead of the agentUrl in the files
  --db FILE         keep the runs. DB_PATH=FILE tracebench then opens them

Environment:
  MODEL and its credentials  the real model to use, as in the server
  JUDGE_MODEL                optional model for LLM-as-a-judge checks
  TRACEBENCH_TOKEN           Bearer CI token used by --publish
  AGENT_KEY                  sent to your own agent as a Bearer token

Exit codes: 0 passed, 1 a test failed or regressed, 2 wrong options or files,
3 couldn't run (agent unreachable, bad credentials, model error).
`

const exportUsage = `Usage: tracebench export PROJECT [--server URL]

Prints a project as a file for "tracebench test". PROJECT is its id or exact name.
The agent's key is never included.

Options:
  --server URL   default http://127.0.0.1:4680. Servers with accounts aren't supported
`

const importUsage = `Usage: tracebench import FILE... [--server URL]

Creates a new project in a running server from each file. It never changes the
projects already there.

Options:
  --server URL   default http://127.0.0.1:4680. Servers with accounts aren't supported
`

const defaultServer = "http://127.0.0.1:4680"

// App is what the commands need from outside.
type App struct {
	Version        string
	Model          func(context.Context) (agent.Model, error)         // the one set in the environment
	ModelByName    func(context.Context, string) (agent.Model, error) // optional override for --models
	Getenv         func(string) string
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Sessions       func(context.Context) (map[string]agent.Model, []error) // optional override for connect
}

// exitError ends a command with a code other than OK.
type exitError struct {
	code int
	err  error
}

func (e exitError) Error() string { return e.err.Error() }

func misused(format string, a ...any) error { return exitError{Misused, fmt.Errorf(format, a...)} }
func broken(format string, a ...any) error  { return exitError{Broken, fmt.Errorf(format, a...)} }

// Run executes the command in args and returns the process's exit code.
func (a App) Run(ctx context.Context, args []string) int {
	err := a.run(ctx, args)
	if ctx.Err() != nil {
		fmt.Fprintln(a.Stderr, "tracebench: interrupted")
		return Interrupted
	}
	if err == nil {
		return OK
	}
	var e exitError
	if !errors.As(err, &e) {
		e = exitError{Broken, err}
	}
	if e.code != Failed { // the results already say what failed
		fmt.Fprintln(a.Stderr, "tracebench:", err)
	}
	return e.code
}

func (a App) run(ctx context.Context, args []string) error {
	switch args[0] {
	case "init":
		return a.initCmd(ctx, args[1:])
	case "dev":
		return a.dev(ctx, args[1:])
	case "test":
		return a.test(ctx, args[1:])
	case "export":
		return a.export(ctx, args[1:])
	case "import":
		return a.importFiles(ctx, args[1:])
	case "connect":
		return a.connect(ctx, args[1:])
	case "help", "--help", "-help", "-h":
		fmt.Fprint(a.Stdout, usage)
		return nil
	case "version", "--version", "-version", "-v":
		fmt.Fprintln(a.Stdout, "tracebench", a.Version)
		return nil
	}
	return misused("unknown command %q. See \"tracebench help\"", args[0])
}

// parse reads flags placed before or after the other arguments, which it returns.
// When asked for help it prints it and done is true.
func (a App) parse(fs *flag.FlagSet, help string, args []string) (rest []string, done bool, err error) {
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	for {
		if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(a.Stdout, help)
			return nil, true, nil
		} else if err != nil {
			return nil, false, misused("%w. See \"tracebench %s --help\"", err, fs.Name())
		}
		left := fs.Args()
		if n := len(args) - len(left); n > 0 && args[n-1] == "--" {
			return append(rest, left...), false, nil
		}
		if len(left) == 0 {
			return rest, false, nil
		}
		rest, args = append(rest, left[0]), left[1:]
	}
}
