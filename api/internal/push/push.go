// Package push implements heartbeat (push) monitors: GET/POST /api/push/{token}
// records a result, and a sweep every 15s marks silent monitors down.
package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/cryskram/nightjar/internal/core"
	"github.com/jackc/pgx/v5"
)

func Register(a *core.App) {
	a.Handle("GET /api/push/{token}", func(w http.ResponseWriter, r *http.Request) error {
		return heartbeat(a, w, r)
	})
	a.Handle("POST /api/push/{token}", func(w http.ResponseWriter, r *http.Request) error {
		return heartbeat(a, w, r)
	})
	a.Job("overdue_push_sweep", 15*time.Second, func(ctx context.Context, q core.Q) error {
		return overduePushSweep(a, ctx, q, core.Now())
	})
}

type heartbeatResponse struct {
	OK        bool `json:"ok"`
	MonitorID int  `json:"monitor_id"`
}

func heartbeat(a *core.App, w http.ResponseWriter, r *http.Request) error {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "up"
	}
	if status != "up" && status != "down" {
		return core.Err(422, "status must be 'up' or 'down'")
	}
	token := r.PathValue("token")
	m, err := core.One[core.Monitor](r.Context(), a.DB, "SELECT "+core.MonitorCols+
		" FROM monitors WHERE type = 'push' AND enabled AND config->>'token' = $1 ORDER BY id LIMIT 1", token)
	if errors.Is(err, pgx.ErrNoRows) {
		return core.Err(404, "unknown push token")
	}
	if err != nil {
		return err
	}
	outcome := core.Outcome{OK: status != "down"}
	if status == "down" {
		outcome.Error = r.URL.Query().Get("msg")
	}
	now := core.Now()
	if err := core.Tx(r.Context(), a.DB, func(q core.Q) error {
		return a.RecordResult(r.Context(), q, &m, outcome, now)
	}); err != nil {
		return err
	}
	return core.JSON(w, http.StatusOK, heartbeatResponse{OK: true, MonitorID: m.ID})
}

// overduePushSweep marks push monitors down when no heartbeat arrived within
// interval_s + grace_s (default grace 60s). The job framework wraps it in a transaction.
func overduePushSweep(a *core.App, ctx context.Context, q core.Q, now time.Time) error {
	monitors, err := core.All[core.Monitor](ctx, q, "SELECT "+core.MonitorCols+
		" FROM monitors WHERE type = 'push' AND enabled ORDER BY id")
	if err != nil {
		return err
	}
	for i := range monitors {
		m := &monitors[i]
		if m.Status == "down" {
			continue
		}
		reference := m.CreatedAt
		if m.LastCheckedAt != nil {
			reference = *m.LastCheckedAt
		}
		limit := float64(m.IntervalS) + graceSeconds(m.Config)
		silent := now.Sub(reference).Seconds()
		if silent > limit {
			outcome := core.Outcome{OK: false, Error: fmt.Sprintf("no heartbeat for %ds", int(silent))}
			if err := a.RecordResult(ctx, q, m, outcome, now); err != nil {
				return err
			}
		}
	}
	return nil
}

func graceSeconds(cfg map[string]any) float64 {
	v, ok := cfg["grace_s"]
	if !ok {
		return 60
	}
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, err := n.Float64()
		if err == nil {
			return f
		}
	}
	return 60
}
