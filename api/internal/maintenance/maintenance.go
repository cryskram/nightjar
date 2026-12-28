// Package maintenance holds maintenance windows, which suppress notifications during planned work.
package maintenance

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/cryskram/nightjar/internal/core"
	"github.com/jackc/pgx/v5"
)

const windowCols = "id, monitor_id, starts_at, ends_at, reason, created_at"

type window struct {
	ID        int       `db:"id" json:"id"`
	MonitorID *int      `db:"monitor_id" json:"monitor_id"`
	StartsAt  time.Time `db:"starts_at" json:"starts_at"`
	EndsAt    time.Time `db:"ends_at" json:"ends_at"`
	Reason    *string   `db:"reason" json:"reason"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// In reports whether a global or monitor-specific window covers at ([starts_at, ends_at)).
func In(ctx context.Context, q core.Q, monitorID int, at time.Time) (bool, error) {
	_, err := core.One[struct {
		ID int `db:"id"`
	}](ctx, q, `SELECT id FROM maintenance_windows
		WHERE starts_at <= $1 AND ends_at > $2 AND (monitor_id IS NULL OR monitor_id = $3) LIMIT 1`,
		at.UTC(), at.UTC(), monitorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Register mounts the /api/maintenance routes and appends the suppressor.
func Register(a *core.App) {
	a.Suppressors = append(a.Suppressors, func(ctx context.Context, q core.Q, m *core.Monitor) (bool, error) {
		return In(ctx, q, m.ID, core.Now())
	})

	a.Handle("GET /api/maintenance", func(w http.ResponseWriter, r *http.Request) error {
		active, err := core.QueryBool(r, "active")
		if err != nil {
			return err
		}
		sql := "SELECT " + windowCols + " FROM maintenance_windows WHERE true"
		args := []any{}
		if active != nil {
			now := core.Now()
			if *active {
				sql += " AND starts_at <= $1 AND ends_at > $1"
			} else {
				sql += " AND NOT (starts_at <= $1 AND ends_at > $1)"
			}
			args = append(args, now)
		}
		rows, err := core.All[window](r.Context(), a.DB, sql+" ORDER BY id", args...)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, rows)
	})

	a.Handle("POST /api/maintenance", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			MonitorID *int    `json:"monitor_id"`
			StartsAt  string  `json:"starts_at"`
			EndsAt    string  `json:"ends_at"`
			Reason    *string `json:"reason"`
		}
		if err := core.Decode(w, r, &in); err != nil {
			return err
		}
		startsAt, err := core.ParseTime(in.StartsAt)
		if err != nil {
			return core.Err(422, "starts_at must be an ISO 8601 time")
		}
		endsAt, err := core.ParseTime(in.EndsAt)
		if err != nil {
			return core.Err(422, "ends_at must be an ISO 8601 time")
		}
		if !endsAt.After(startsAt) {
			return core.Err(422, "ends_at must be after starts_at")
		}
		if in.MonitorID != nil {
			if _, err := core.GetMonitor(r.Context(), a.DB, *in.MonitorID); err != nil {
				return err
			}
		}
		row, err := core.One[window](r.Context(), a.DB, `INSERT INTO maintenance_windows
			(monitor_id, starts_at, ends_at, reason, created_at) VALUES ($1, $2, $3, $4, $5)
			RETURNING `+windowCols, in.MonitorID, startsAt, endsAt, in.Reason, core.Now())
		if err != nil {
			return err
		}
		return core.JSON(w, 201, &row)
	})

	a.Handle("GET /api/maintenance/{id}", func(w http.ResponseWriter, r *http.Request) error {
		row, err := getWindow(r.Context(), a, r)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, row)
	})

	a.Handle("DELETE /api/maintenance/{id}", func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		tag, err := a.DB.Exec(r.Context(), "DELETE FROM maintenance_windows WHERE id = $1", id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return core.Err(404, "maintenance window not found")
		}
		w.WriteHeader(204)
		return nil
	})
}

func getWindow(ctx context.Context, a *core.App, r *http.Request) (*window, error) {
	id, err := core.PathID(r)
	if err != nil {
		return nil, err
	}
	row, err := core.One[window](ctx, a.DB, "SELECT "+windowCols+" FROM maintenance_windows WHERE id = $1", id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, core.Err(404, "maintenance window not found")
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}
