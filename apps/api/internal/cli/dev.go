package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"tracebench/internal/api"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/workspace"
	"tracebench/static"
)

const devUsage = `Usage: tracebench dev [FILE|DIR...] [options]

Starts the local TraceBench web UI synced directly with *.tracebench.json files in
your repository. Edits in the UI write back to disk, and edits in your editor reload
automatically. Runs and traces are kept in .tracebench/runs.db.

Options:
  --addr ADDR    listen address (default: ADDR env or 127.0.0.1:4680)
  --db FILE      SQLite database for runs/traces (default: .tracebench/runs.db)
  --lang es|en   default UI language (default: LOCALE env or es)
  --models LIST  comma-separated model IDs available in the UI picker (default: MODELS env)

Environment:
  MODEL and its credentials  the real model to use (defaults to simulated sim-1)
  MODELS                     comma-separated model IDs for side-by-side comparison
  JUDGE_MODEL                optional model for LLM-as-a-judge checks
`

func (a App) dev(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	addrFlag := fs.String("addr", cmp.Or(a.Getenv("ADDR"), "127.0.0.1:4680"), "")
	dbFlag := fs.String("db", cmp.Or(a.Getenv("DB_PATH"), filepath.Join(".tracebench", "runs.db")), "")
	langFlag := fs.String("lang", cmp.Or(a.Getenv("LOCALE"), project.Spanish), "")
	modelsFlag := fs.String("models", a.Getenv("MODELS"), "")
	targets, done, err := a.parse(fs, devUsage, args)
	if err != nil || done {
		return err
	}
	if *langFlag != project.Spanish && *langFlag != project.English {
		return misused("--lang must be es or en")
	}
	if a.Getenv("ALLOW_NO_ACCOUNTS") != "1" && !isLoopbackAddr(*addrFlag) {
		return misused("--addr %s lets other machines write to your workspace: bind to 127.0.0.1 or set ALLOW_NO_ACCOUNTS=1", *addrFlag)
	}

	root, err := os.Getwd()
	if err != nil {
		return broken("can't determine working directory: %w", err)
	}
	if len(targets) == 1 {
		if info, err := os.Stat(targets[0]); err == nil && info.IsDir() {
			if abs, err := filepath.Abs(targets[0]); err == nil {
				root = abs
			}
		}
	}
	for _, t := range targets {
		if _, err := os.Stat(t); err != nil {
			return misused("%s: %v", t, unwrapPathErr(err))
		}
	}

	ws, err := workspace.New(root, targets...)
	if err != nil {
		return broken("can't open workspace: %w", err)
	}

	dbPath := *dbFlag
	if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return broken("can't create %s: %w", dir, err)
		}
	}
	st, err := store.Open(dbPath, "")
	if err != nil {
		return broken("can't open %s: %w", dbPath, err)
	}
	defer st.Close()

	model, err := a.Model(ctx)
	if err != nil {
		return exitError{Broken, err}
	}

	srv, err := api.NewWorkspace(ctx, st, model, static.Dist(), *langFlag, ws)
	if err != nil {
		return broken("can't load workspace: %w", err)
	}
	if list := parseModelList(*modelsFlag); len(list) > 0 {
		srv.SetModels(list)
	}
	srv.AllowedHosts = strings.FieldsFunc(a.Getenv("ALLOWED_HOSTS"), func(c rune) bool { return c == ',' || c == ' ' })

	ln, err := net.Listen("tcp", *addrFlag)
	if errors.Is(err, syscall.EADDRINUSE) {
		return broken("%s is already in use: stop the other server or pass --addr 127.0.0.1:4690", *addrFlag)
	}
	if err != nil {
		return broken("can't listen on %s: %w", *addrFlag, err)
	}
	defer ln.Close()

	hs := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	syncDone := make(chan struct{})
	go func() {
		defer close(syncDone)
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = ws.Sync(ctx, st)
			}
		}
	}()

	served := make(chan error, 1)
	go func() { served <- hs.Serve(ln) }()

	files := ws.Files()
	info := ws.Info()
	fmt.Fprintf(a.Stdout, "TraceBench dev (%s)\n", ws.Root())
	fmt.Fprintf(a.Stdout, "  UI:       http://%s\n", ln.Addr())
	fmt.Fprintf(a.Stdout, "  Model:    %s\n", model.Name())
	fmt.Fprintf(a.Stdout, "  Database: %s\n", dbPath)
	if len(files) == 0 {
		fmt.Fprintln(a.Stdout, "  Files:    none yet (run \"tracebench init\" or create one in the UI)")
	} else {
		fmt.Fprintf(a.Stdout, "  Files:    %d synced (%s)\n", len(files), strings.Join(files, ", "))
	}
	for _, fe := range info.Errors {
		fmt.Fprintf(a.Stderr, "  warning: %s: %s\n", fe.File, fe.Error)
	}

	select {
	case err := <-served:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	limited, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if hs.Shutdown(limited) != nil {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		_ = srv.Stop(stopCtx)
		_ = hs.Shutdown(stopCtx)
	}
	<-syncDone
	return nil
}

func unwrapPathErr(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return host == "localhost" || err == nil && ip.Unmap().IsLoopback()
}
