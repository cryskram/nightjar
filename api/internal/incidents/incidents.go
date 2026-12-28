// Package incidents opens incidents on failed checks, resolves them on recovery and serves the API.
package incidents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cryskram/nightjar/internal/core"
	"github.com/jackc/pgx/v5"
)

type IncidentOut struct {
	ID           int        `json:"id"`
	MonitorID    int        `json:"monitor_id"`
	MonitorName  string     `json:"monitor_name"`
	StartedAt    time.Time  `json:"started_at"`
	ResolvedAt   *time.Time `json:"resolved_at"`
	Cause        *string    `json:"cause"`
	Acknowledged bool       `json:"acknowledged"`
	DurationS    float64    `json:"duration_s"`
}

type incidentRow struct {
	ID           int        `db:"id"`
	MonitorID    int        `db:"monitor_id"`
	MonitorName  string     `db:"monitor_name"`
	StartedAt    time.Time  `db:"started_at"`
	ResolvedAt   *time.Time `db:"resolved_at"`
	Cause        *string    `db:"cause"`
	Acknowledged bool       `db:"acknowledged"`
}

func (row incidentRow) out(now time.Time) IncidentOut {
	end := now
	if row.ResolvedAt != nil {
		end = *row.ResolvedAt
	}
	return IncidentOut{
		ID: row.ID, MonitorID: row.MonitorID, MonitorName: row.MonitorName,
		StartedAt: row.StartedAt, ResolvedAt: row.ResolvedAt, Cause: row.Cause,
		Acknowledged: row.Acknowledged, DurationS: end.Sub(row.StartedAt).Seconds(),
	}
}

func Register(a *core.App) {
	a.OnResult(func(ctx context.Context, q core.Q, m *core.Monitor, o core.Outcome, now time.Time) error {
		return onResult(a, ctx, q, m, o, now)
	})
	a.Handle("GET /api/incidents", listIncidents(a))
	a.Handle("GET /api/incidents/{id}", getIncident(a))
	a.Handle("POST /api/incidents/{id}/ack", ackIncident(a))
}

func onResult(a *core.App, ctx context.Context, q core.Q, m *core.Monitor, o core.Outcome, now time.Time) error {
	inc, found, err := openIncident(ctx, q, m.ID)
	if err != nil {
		return err
	}
	if !o.OK && !found {
		cause := o.Error
		if cause == "" {
			cause = "check failed"
		}
		created, err := core.One[core.Incident](ctx, q, `INSERT INTO incidents
			(monitor_id, started_at, cause, acknowledged) VALUES ($1, $2, $3, false)
			RETURNING `+core.IncidentCols, m.ID, now, cause)
		if err != nil {
			return err
		}
		a.EmitIncident(ctx, q, core.IncidentOpened, m, &created)
	} else if o.OK && found {
		resolved, err := core.One[core.Incident](ctx, q,
			"UPDATE incidents SET resolved_at = $2 WHERE id = $1 RETURNING "+core.IncidentCols, inc.ID, now)
		if err != nil {
			return err
		}
		a.EmitIncident(ctx, q, core.IncidentResolved, m, &resolved)
	}
	return nil
}

func openIncident(ctx context.Context, q core.Q, monitorID int) (core.Incident, bool, error) {
	rows, err := core.All[core.Incident](ctx, q,
		"SELECT "+core.IncidentCols+" FROM incidents WHERE monitor_id = $1 AND resolved_at IS NULL ORDER BY id LIMIT 1",
		monitorID)
	if err != nil {
		return core.Incident{}, false, err
	}
	if len(rows) == 0 {
		return core.Incident{}, false, nil
	}
	return rows[0], true, nil
}

func listIncidents(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		var monitorID *int
		if r.URL.Query().Has("monitor_id") {
			n, err := strconv.Atoi(r.URL.Query().Get("monitor_id"))
			if err != nil {
				return core.Err(422, "monitor_id must be an integer")
			}
			monitorID = &n
		}
		open, err := core.QueryBool(r, "open")
		if err != nil {
			return err
		}
		limit, err := core.QueryInt(r, "limit", 50, 1, 1000)
		if err != nil {
			return err
		}
		query := `SELECT i.id, i.monitor_id, m.name AS monitor_name, i.started_at, i.resolved_at,
			i.cause, i.acknowledged FROM incidents i JOIN monitors m ON m.id = i.monitor_id`
		var args []any
		var where []string
		if monitorID != nil {
			args = append(args, *monitorID)
			where = append(where, fmt.Sprintf("i.monitor_id = $%d", len(args)))
		}
		if open != nil {
			if *open {
				where = append(where, "i.resolved_at IS NULL")
			} else {
				where = append(where, "i.resolved_at IS NOT NULL")
			}
		}
		if len(where) > 0 {
			query += " WHERE " + strings.Join(where, " AND ")
		}
		args = append(args, limit)
		query += fmt.Sprintf(" ORDER BY i.started_at DESC, i.id DESC LIMIT $%d", len(args))
		rows, err := core.All[incidentRow](r.Context(), a.DB, query, args...)
		if err != nil {
			return err
		}
		now := core.Now()
		out := make([]IncidentOut, len(rows))
		for i, row := range rows {
			out[i] = row.out(now)
		}
		return core.JSON(w, 200, out)
	}
}

func incidentByID(ctx context.Context, q core.Q, id int) (incidentRow, error) {
	return core.One[incidentRow](ctx, q, `SELECT i.id, i.monitor_id, m.name AS monitor_name,
		i.started_at, i.resolved_at, i.cause, i.acknowledged
		FROM incidents i JOIN monitors m ON m.id = i.monitor_id WHERE i.id = $1`, id)
}

func getIncident(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		row, err := incidentByID(r.Context(), a.DB, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return core.Err(404, "incident not found")
		}
		if err != nil {
			return err
		}
		return core.JSON(w, 200, row.out(core.Now()))
	}
}

func ackIncident(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		row, err := incidentByID(r.Context(), a.DB, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return core.Err(404, "incident not found")
		}
		if err != nil {
			return err
		}
		if _, err := a.DB.Exec(r.Context(), "UPDATE incidents SET acknowledged = true WHERE id = $1", id); err != nil {
			return err
		}
		row.Acknowledged = true
		return core.JSON(w, 200, row.out(core.Now()))
	}
}
