package retention

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

func Register(a *core.App) {
	a.Handle("GET /api/retention", getRetention(a))
	a.Handle("POST /api/retention/run", runRetention(a))
	a.Job("rollup", 5*time.Minute, func(ctx context.Context, q core.Q) error {
		return Rollup(ctx, q, utcnow())
	})
	a.Job("prune", time.Hour, func(ctx context.Context, q core.Q) error {
		_, _, err := Prune(ctx, q, utcnow())
		return err
	})
}

func envDays(name string, fallback int) int {
	s := os.Getenv(name)
	if s == "" {
		return fallback
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return fallback
	}
	return n
}

func retentionDays() int         { return envDays("RETENTION_DAYS", 30) }
func incidentRetentionDays() int { return envDays("INCIDENT_RETENTION_DAYS", 365) }

// Prune deletes expired check results and resolved incidents after keeping daily totals.
func Prune(ctx context.Context, q core.Q, now time.Time) (checks, incidents int64, err error) {
	if err = Rollup(ctx, q, now); err != nil {
		return 0, 0, err
	}
	checkCutoff := now.Add(-time.Duration(retentionDays()) * 24 * time.Hour)
	incidentCutoff := now.Add(-time.Duration(incidentRetentionDays()) * 24 * time.Hour)
	tag, err := q.Exec(ctx, "DELETE FROM check_results WHERE ts < $1", checkCutoff)
	if err != nil {
		return 0, 0, err
	}
	checks = tag.RowsAffected()
	tag, err = q.Exec(ctx, `DELETE FROM incidents
		WHERE resolved_at IS NOT NULL AND resolved_at < $1`, incidentCutoff)
	if err != nil {
		return 0, 0, err
	}
	incidents = tag.RowsAffected()
	return checks, incidents, nil
}

type retentionBody struct {
	RetentionDays         int     `json:"retention_days"`
	IncidentRetentionDays int     `json:"incident_retention_days"`
	CheckResults          int64   `json:"check_results"`
	OldestCheckTS         *string `json:"oldest_check_ts"`
}

func getRetention(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		var count int64
		var oldest *time.Time
		if err := a.DB.QueryRow(r.Context(),
			"SELECT count(*), min(ts) FROM check_results").Scan(&count, &oldest); err != nil {
			return err
		}
		var oldestOut *string
		if oldest != nil {
			s := core.ISO(*oldest)
			oldestOut = &s
		}
		return core.JSON(w, 200, retentionBody{
			RetentionDays:         retentionDays(),
			IncidentRetentionDays: incidentRetentionDays(),
			CheckResults:          count,
			OldestCheckTS:         oldestOut,
		})
	}
}

type runBody struct {
	CheckResults int64 `json:"check_results"`
	Incidents    int64 `json:"incidents"`
}

func runRetention(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body runBody
		err := core.Tx(r.Context(), a.DB, func(q core.Q) error {
			var err error
			body.CheckResults, body.Incidents, err = Prune(r.Context(), q, utcnow())
			return err
		})
		if err != nil {
			return err
		}
		return core.JSON(w, 200, body)
	}
}
