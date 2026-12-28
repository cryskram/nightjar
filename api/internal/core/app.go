package core

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	IncidentOpened   = "incident.opened"
	IncidentResolved = "incident.resolved"
)

type (
	CheckFunc    func(ctx context.Context, m *Monitor) Outcome
	NotifyFunc   func(ctx context.Context, config, message map[string]any) error
	SuppressFunc func(ctx context.Context, q Q, m *Monitor) (bool, error)
	IncidentFunc func(ctx context.Context, event string, m *Monitor, i *Incident) error
	// ResultFunc runs inside the result's transaction. A Change it returns is announced after the commit.
	ResultFunc func(ctx context.Context, q Q, m *Monitor, o Outcome, now time.Time) (*Change, error)
)

// Change is an incident that a result opened or resolved.
type Change struct {
	Event    string
	Incident *Incident
}

type job struct {
	name  string
	every time.Duration
	run   func(ctx context.Context, q Q) error
	last  time.Time
}

// App is what features plug into. Each feature package has a Register(*App) that main calls once.
type App struct {
	DB          *pgxpool.Pool
	Mux         *http.ServeMux
	Checks      map[string]CheckFunc
	Notifiers   map[string]NotifyFunc
	Suppressors []SuppressFunc

	jobs       []*job
	onResult   []ResultFunc
	onIncident []IncidentFunc
}

func New(db *pgxpool.Pool) *App {
	return &App{DB: db, Mux: http.NewServeMux(), Checks: map[string]CheckFunc{}, Notifiers: map[string]NotifyFunc{}}
}

// Job runs fn in its own transaction in the worker, at start and then at this interval.
func (a *App) Job(name string, every time.Duration, fn func(context.Context, Q) error) {
	a.jobs = append(a.jobs, &job{name: name, every: every, run: fn})
}

// OnResult runs with every stored check. m.Status is already the new status.
func (a *App) OnResult(fn ResultFunc)     { a.onResult = append(a.onResult, fn) }
func (a *App) OnIncident(fn IncidentFunc) { a.onIncident = append(a.onIncident, fn) }

func (a *App) EmitIncident(ctx context.Context, event string, m *Monitor, i *Incident) {
	for _, fn := range a.onIncident {
		if err := fn(ctx, event, m, i); err != nil {
			slog.Error("subscriber failed", "event", event, "err", err)
		}
	}
}

// RecordResult stores one outcome and updates the monitor, then announces the incidents that changed.
func (a *App) RecordResult(ctx context.Context, m *Monitor, o Outcome, now time.Time) error {
	var changes []*Change
	if err := Tx(ctx, a.DB, func(q Q) (err error) {
		changes, err = a.store(ctx, q, m, o, now)
		return err
	}); err != nil {
		return err
	}
	// Alerts go out after the commit: a slow mail server must not hold a row lock, and a caller that hangs up must not lose them.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	for _, c := range changes {
		a.EmitIncident(ctx, c.Event, m, c.Incident)
	}
	return nil
}

func (a *App) store(ctx context.Context, q Q, m *Monitor, o Outcome, now time.Time) ([]*Change, error) {
	o.Error = Clip(o.Error, 2000)
	status := "down"
	if o.OK {
		status = "up"
	}
	// The update comes first: its row lock stops two processes from opening the same incident twice.
	if _, err := q.Exec(ctx, "UPDATE monitors SET status = $2, last_checked_at = $3 WHERE id = $1", m.ID, status, now); err != nil {
		return nil, err
	}
	_, err := q.Exec(ctx, `INSERT INTO check_results (monitor_id, ts, ok, latency_ms, status_code, error)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''))`, m.ID, now, o.OK, o.LatencyMS, o.StatusCode, o.Error)
	if err != nil {
		return nil, err
	}
	m.Status, m.LastCheckedAt = status, &now
	var changes []*Change
	for _, fn := range a.onResult {
		var c *Change
		// A savepoint, so a failing subscriber cannot undo the check result.
		err := Tx(ctx, q, func(q Q) (err error) {
			c, err = fn(ctx, q, m, o, now)
			return err
		})
		if err != nil {
			slog.Error("subscriber failed", "event", "check.completed", "err", err)
		} else if c != nil {
			changes = append(changes, c)
		}
	}
	return changes, nil
}

func (a *App) runCheck(ctx context.Context, m *Monitor) (o Outcome) {
	defer func() { // a check must never stop the worker
		if p := recover(); p != nil {
			o = Outcome{Error: fmt.Sprint("check crashed: ", p)}
		}
	}()
	return a.Checks[m.Type](ctx, m)
}

var retryDelay = 5 * time.Second // shorter in tests

// RunDueChecks checks every enabled monitor whose interval has passed, at most 16 at a time.
func (a *App) RunDueChecks(ctx context.Context, now time.Time) error {
	monitors, err := All[Monitor](ctx, a.DB, "SELECT "+MonitorCols+" FROM monitors WHERE enabled ORDER BY id")
	if err != nil {
		return err
	}
	slots := make(chan struct{}, 16)
	var wg sync.WaitGroup
	for _, m := range monitors {
		due := m.LastCheckedAt == nil || now.Sub(*m.LastCheckedAt) >= time.Duration(m.IntervalS)*time.Second
		if a.Checks[m.Type] == nil || !due {
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			o := a.runCheck(ctx, &m)
			if !o.OK && m.Status != "down" { // one hiccup must not open an incident
				select {
				case <-ctx.Done():
				case <-time.After(retryDelay):
					o = a.runCheck(ctx, &m)
				}
			}
			if ctx.Err() != nil {
				return // shutting down: a cancelled check says nothing about the site
			}
			if err := a.RecordResult(ctx, &m, o, now); err != nil {
				slog.Error("result not stored", "monitor", m.ID, "err", err)
			}
		})
	}
	wg.Wait()
	return nil
}

func (a *App) runDueJobs(ctx context.Context) {
	for _, j := range a.jobs {
		if !j.last.IsZero() && time.Since(j.last) < j.every {
			continue
		}
		j.last = time.Now()
		if err := Tx(ctx, a.DB, func(q Q) error { return j.run(ctx, q) }); err != nil {
			slog.Error("job failed", "job", j.name, "err", err)
		}
	}
}

// Work runs due checks and jobs until ctx ends.
func (a *App) Work(ctx context.Context, tick time.Duration) {
	for {
		if err := a.RunDueChecks(ctx, Now()); err != nil {
			slog.Error("checks not run", "err", err)
		}
		a.runDueJobs(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(tick):
		}
	}
}
