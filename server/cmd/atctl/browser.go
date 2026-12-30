package main

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/browserd"
	"github.com/touwaeriol/agent-teams/server/internal/browserd/egress"
	"github.com/touwaeriol/agent-teams/server/internal/browserd/shim"
	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
)

func browserDir() string {
	return cmp.Or(os.Getenv("AGENT_TEAMS_BROWSER_DIR"), "/run/agent-teams-browser")
}

func browserLog() *slog.Logger { return slog.New(slog.NewJSONHandler(os.Stderr, nil)) }

func browserdCmd(ctx context.Context, args []string) error {
	dir := browserDir()
	if isHealthcheck(args) {
		return checkSocket(ctx, browserd.Socket(dir), "/livez")
	}
	cfg, err := browserd.LoadConfig(dir, os.Getenv)
	if err != nil {
		return err
	}
	s, err := browserd.New(ctx, cfg, browserLog())
	if err != nil {
		return err
	}
	return s.Run()
}

func browserEgressCmd(ctx context.Context, args []string) error {
	dir := browserDir()
	if isHealthcheck(args) {
		return checkSocket(ctx, egress.ControlSocket(dir), "/healthz")
	}
	return egress.Command(ctx, dir, browserLog())
}

func browserShimCmd(ctx context.Context, _ []string) error {
	return shim.Run(ctx, shim.FromEnv(os.Getenv), os.Stderr)
}

func isHealthcheck(args []string) bool { return len(args) > 0 && args[0] == "healthcheck" }

func checkSocket(ctx context.Context, path, url string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost"+url, nil)
	if err != nil {
		return err
	}
	resp, err := sock.Client(path).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", url, resp.StatusCode)
	}
	return nil
}
