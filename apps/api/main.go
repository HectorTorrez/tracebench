package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"tracebench/internal/agent"
	"tracebench/internal/api"
	"tracebench/internal/cli"
	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/static"
)

// stopTime is how long the runs in progress have to finish when the server stops.
const stopTime = 30 * time.Second

// version is set when a release is built.
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		app := cli.App{Version: version, Model: chooseModel, Getenv: os.Getenv, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
		code := app.Run(ctx, os.Args[1:])
		stop()
		os.Exit(code)
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// chooseModel returns the model set in the environment, or the simulated one.
func chooseModel(ctx context.Context) (agent.Model, error) {
	return agent.NewModel(ctx, os.Getenv("MODEL"))
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// With a GitHub app anyone can sign in. Without one the server is for a single person.
	gh := api.GitHub{ClientID: os.Getenv("GITHUB_CLIENT_ID"), ClientSecret: os.Getenv("GITHUB_CLIENT_SECRET"),
		Web: os.Getenv("GITHUB_URL"), API: os.Getenv("GITHUB_API_URL")}
	public, secret := gh.ClientID != "", os.Getenv("SECRET_KEY")
	addr := cmp.Or(os.Getenv("ADDR"), "127.0.0.1:4680")
	if err := checkSettings(gh, secret, addr, os.Getenv("MODEL"), os.Getenv("ALLOW_NO_ACCOUNTS") == "1"); err != nil {
		return err
	}

	ln, err := listen(addr)
	if err != nil {
		return err
	}
	defer ln.Close()

	dbPath := cmp.Or(os.Getenv("DB_PATH"), "tracebench.db")
	st, err := store.Open(dbPath, secret)
	if err != nil {
		return err
	}
	defer st.Close()

	lang := cmp.Or(os.Getenv("LOCALE"), project.Spanish)
	if lang != project.Spanish && lang != project.English {
		return errors.New("LOCALE must be es or en")
	}
	var srv *api.Server
	mode := "GitHub accounts"
	if public {
		srv = api.NewPublic(st, gh, static.Dist(), lang)
	} else {
		model, err := chooseModel(ctx)
		if err != nil {
			return err
		}
		if srv, err = api.New(ctx, st, model, static.Dist(), lang); err != nil {
			return err
		}
		if raw := strings.TrimSpace(os.Getenv("MODELS")); raw != "" {
			var list []string
			for _, m := range strings.Split(raw, ",") {
				if m = strings.TrimSpace(m); m != "" {
					list = append(list, m)
				}
			}
			srv.SetModels(list)
		}
		mode = model.Name()
	}

	if dir := os.Getenv("DOWNLOADS"); dir != "" {
		if err := srv.SetDownloads(dir); err != nil {
			return err
		}
	}
	srv.AllowedHosts = strings.FieldsFunc(os.Getenv("ALLOWED_HOSTS"), func(c rune) bool { return c == ',' || c == ' ' })

	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
	hs.RegisterOnShutdown(srv.Disconnect) // they wait for work, which would delay the stop
	served := make(chan error, 1)
	go func() { served <- hs.Serve(ln) }()
	if abs, err := filepath.Abs(dbPath); err == nil {
		dbPath = abs
	}
	log.Printf("TraceBench on http://%s with %s, database %s", ln.Addr(), mode, dbPath)

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	stop() // a second signal ends the process at once
	log.Printf("stopping: runs in progress have %s to finish, press Ctrl+C again to leave now", stopTime)
	limited, cancel := context.WithTimeout(context.Background(), stopTime)
	defer cancel()
	if hs.Shutdown(limited) == nil {
		return nil
	}
	log.Print("some runs didn't finish in time, so they were cancelled")
	limited, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Stop(limited)
	_ = hs.Shutdown(limited) // lets the cancelled runs answer
	return nil
}

// checkSettings refuses combinations that would leave the server open by mistake.
func checkSettings(gh api.GitHub, secret, addr, model string, allowNoAccounts bool) error {
	switch public := gh.ClientID != ""; {
	case !public && (gh.ClientSecret != "" || secret != ""):
		return errors.New("GITHUB_CLIENT_SECRET and SECRET_KEY are for accounts, which also need GITHUB_CLIENT_ID: set it, or leave them all out")
	case public && gh.ClientSecret == "":
		return errors.New("GITHUB_CLIENT_ID needs GITHUB_CLIENT_SECRET")
	case public && len(secret) < 32:
		return errors.New("with accounts, set SECRET_KEY to at least 32 random characters: openssl rand -hex 32")
	case public && model != "":
		return errors.New("MODEL would spend your credits on every visitor: with accounts, leave it out and let each person add their own key")
	case !public && !allowNoAccounts && !loopback(addr):
		return fmt.Errorf("ADDR=%s lets other machines in, and without accounts anyone who gets in can use everything: "+
			"set up GitHub accounts, or set ALLOW_NO_ACCOUNTS=1 if only people you trust can reach it", addr)
	}
	return nil
}

func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return true // listening on it fails with a better explanation
	}
	ip, err := netip.ParseAddr(host)
	return host == "localhost" || err == nil && ip.Unmap().IsLoopback()
}

func listen(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if errors.Is(err, syscall.EADDRINUSE) {
		return nil, fmt.Errorf("%s is already in use, maybe by another TraceBench: stop it, or set ADDR to another address, such as ADDR=127.0.0.1:4690", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("can't listen on ADDR=%s: %w", addr, err)
	}
	return ln, nil
}
