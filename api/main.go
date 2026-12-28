// Nightjar watches your websites and tells the world how they are doing.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cryskram/nightjar/internal/badges"
	"github.com/cryskram/nightjar/internal/checks"
	"github.com/cryskram/nightjar/internal/configio"
	"github.com/cryskram/nightjar/internal/core"
	"github.com/cryskram/nightjar/internal/ctl"
	"github.com/cryskram/nightjar/internal/export"
	"github.com/cryskram/nightjar/internal/httpd"
	"github.com/cryskram/nightjar/internal/incidents"
	"github.com/cryskram/nightjar/internal/maintenance"
	"github.com/cryskram/nightjar/internal/metrics"
	"github.com/cryskram/nightjar/internal/monitors"
	"github.com/cryskram/nightjar/internal/notify"
	"github.com/cryskram/nightjar/internal/push"
	"github.com/cryskram/nightjar/internal/retention"
	"github.com/cryskram/nightjar/internal/stats"
	"github.com/cryskram/nightjar/internal/status"
	"github.com/cryskram/nightjar/internal/tags"
	"github.com/cryskram/nightjar/internal/traffic"
)

//go:embed openapi.json
var openapi []byte

const usage = `usage: nightjar COMMAND

  api         serve the HTTP API on :8000
  worker      run checks and periodic jobs
  key NAME    create an API key and print it once
  seed        add demo monitors through the API
  ctl ...     manage monitors through the API (nightjar ctl --help)
  health      exit 0 when the local API answers`

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch args[0] {
	case "api":
		err = serve(ctx)
	case "worker":
		err = work(ctx)
	case "key":
		err = key(ctx, args[1:])
	case "health":
		err = health()
	case "seed":
		os.Exit(ctl.Seed(args[1:], os.Stdout, os.Stderr))
	case "ctl":
		os.Exit(ctl.Main(args[1:], os.Stdout, os.Stderr))
	default:
		err = errors.New(usage)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func open(ctx context.Context) (*core.App, error) {
	db, err := core.Open(ctx, core.Env("DATABASE_URL", "postgres://nightjar:nightjar@localhost:5432/nightjar"))
	if err != nil {
		return nil, err
	}
	a := core.New(db)
	for _, register := range []func(*core.App){
		httpd.Register, status.Register, monitors.Register, checks.Register, push.Register, incidents.Register,
		notify.Register, maintenance.Register, tags.Register, stats.Register, badges.Register, export.Register,
		retention.Register, traffic.Register, metrics.Register, configio.Register,
	} {
		register(a)
	}
	return a, nil
}

func serve(ctx context.Context) error {
	a, err := open(ctx)
	if err != nil {
		return err
	}
	defer a.DB.Close()
	a.Mux.HandleFunc("GET /api/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(openapi)
	})
	srv := &http.Server{Addr: ":8000", Handler: httpd.Handler(a), ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 5 * time.Minute, IdleTimeout: 2 * time.Minute}
	if addr := core.Env("NIGHTJAR_ADDR", ""); addr != "" {
		srv.Addr = addr
	}
	done := make(chan error, 1)
	go func() {
		<-ctx.Done()
		wait, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		done <- srv.Shutdown(wait)
	}()
	slog.Info("api listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-done
}

func work(ctx context.Context) error {
	a, err := open(ctx)
	if err != nil {
		return err
	}
	defer a.DB.Close()
	tick := time.Duration(max(1, core.EnvInt("WORKER_TICK_S", 5))) * time.Second
	slog.Info("worker started", "check_types", len(a.Checks), "tick", tick.String())
	a.Work(ctx, tick)
	return nil
}

func key(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: nightjar key NAME")
	}
	a, err := open(ctx)
	if err != nil {
		return err
	}
	defer a.DB.Close()
	_, secret, err := httpd.Mint(ctx, a.DB, args[0])
	if err == nil {
		fmt.Println(secret)
	}
	return err
}

func health() error {
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://localhost:8000/api/healthz")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("API answered %d", res.StatusCode)
	}
	return nil
}
