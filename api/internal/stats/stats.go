package stats

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

var utcnow = core.Now

var windows = map[string]time.Duration{
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
	"30d": 30 * 24 * time.Hour,
}

func Register(a *core.App) {
	a.Handle("GET /api/monitors/{id}/stats", monitorStats(a))
	a.Handle("GET /api/monitors/{id}/history", monitorHistory(a))
	a.Handle("GET /api/stats/summary", summary(a))
}

func round2(v float64) float64 { return math.RoundToEven(v*100) / 100 }

func monitorOr404(ctx context.Context, q core.Q, id int) error {
	if _, err := core.GetMonitor(ctx, q, id); err != nil {
		var he *core.HTTPError
		if errors.As(err, &he) && he.Status == 404 {
			return core.Err(404, "Monitor not found")
		}
		return err
	}
	return nil
}

func uptimePct(up, checks int64) *float64 {
	if checks == 0 {
		return nil
	}
	v := round2(float64(up) * 100 / float64(checks))
	return &v
}

func windowBounds(r *http.Request) (string, time.Time, time.Time, error) {
	w := "24h"
	if r.URL.Query().Has("window") {
		w = r.URL.Query().Get("window")
	}
	d, ok := windows[w]
	if !ok {
		return "", time.Time{}, time.Time{}, core.Err(422, "window must be 24h, 7d or 30d")
	}
	now := utcnow()
	return w, now.Add(-d), now, nil
}

type latencyStats struct {
	Avg *float64 `json:"avg"`
	P50 *float64 `json:"p50"`
	P95 *float64 `json:"p95"`
	P99 *float64 `json:"p99"`
	Min *float64 `json:"min"`
	Max *float64 `json:"max"`
}

type monitorStatsBody struct {
	Window    string       `json:"window"`
	Checks    int64        `json:"checks"`
	UpChecks  int64        `json:"up_checks"`
	UptimePct *float64     `json:"uptime_pct"`
	Latency   latencyStats `json:"latency_ms"`
}

func monitorStats(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		window, start, end, err := windowBounds(r)
		if err != nil {
			return err
		}
		ctx := r.Context()
		if err := monitorOr404(ctx, a.DB, id); err != nil {
			return err
		}
		var checks, up int64
		if err := a.DB.QueryRow(ctx, `SELECT count(*)::bigint,
			(count(*) FILTER (WHERE ok))::bigint
			FROM check_results
			WHERE monitor_id = $1 AND ts >= $2 AND ts <= $3`, id, start, end).
			Scan(&checks, &up); err != nil {
			return err
		}
		var lat latencyStats
		if err := a.DB.QueryRow(ctx, `SELECT avg(latency_ms),
			percentile_disc(0.50) WITHIN GROUP (ORDER BY latency_ms),
			percentile_disc(0.95) WITHIN GROUP (ORDER BY latency_ms),
			percentile_disc(0.99) WITHIN GROUP (ORDER BY latency_ms),
			min(latency_ms), max(latency_ms)
			FROM check_results
			WHERE monitor_id = $1 AND ts >= $2 AND ts <= $3
			  AND ok AND latency_ms IS NOT NULL`, id, start, end).
			Scan(&lat.Avg, &lat.P50, &lat.P95, &lat.P99, &lat.Min, &lat.Max); err != nil {
			return err
		}
		return core.JSON(w, 200, monitorStatsBody{
			Window: window, Checks: checks, UpChecks: up,
			UptimePct: uptimePct(up, checks), Latency: lat,
		})
	}
}

type historyBucket struct {
	Start        string   `json:"start"`
	Checks       int64    `json:"checks"`
	UptimePct    *float64 `json:"uptime_pct"`
	AvgLatencyMS *float64 `json:"avg_latency_ms"`
}

func monitorHistory(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		_, start, end, err := windowBounds(r)
		if err != nil {
			return err
		}
		buckets, err := core.QueryInt(r, "buckets", 48, 1, 500)
		if err != nil {
			return err
		}
		ctx := r.Context()
		if err := monitorOr404(ctx, a.DB, id); err != nil {
			return err
		}
		bucketSeconds := end.Sub(start).Seconds() / float64(buckets)
		rows, err := a.DB.Query(ctx, `SELECT bucket,
			count(*)::bigint,
			(count(*) FILTER (WHERE ok))::bigint,
			avg(latency_ms) FILTER (WHERE ok AND latency_ms IS NOT NULL)
			FROM (
				SELECT LEAST(FLOOR(EXTRACT(EPOCH FROM (ts - $2::timestamptz)) / $3::double precision), $4::double precision)::int AS bucket,
				       ok, latency_ms
				FROM check_results
				WHERE monitor_id = $1 AND ts >= $2 AND ts <= $5
			) t
			GROUP BY bucket`, id, start, bucketSeconds, buckets-1, end)
		if err != nil {
			return err
		}
		defer rows.Close()
		type agg struct {
			checks int64
			up     int64
			avg    *float64
		}
		byBucket := map[int]agg{}
		for rows.Next() {
			var b int
			var ag agg
			if err := rows.Scan(&b, &ag.checks, &ag.up, &ag.avg); err != nil {
				return err
			}
			byBucket[b] = ag
		}
		if err := rows.Err(); err != nil {
			return err
		}
		out := make([]historyBucket, buckets)
		totalMicros := end.Sub(start).Microseconds()
		for i := range out {
			offset := int64(math.RoundToEven(float64(totalMicros) * (float64(i) / float64(buckets))))
			ag := byBucket[i]
			out[i] = historyBucket{
				Start:        core.ISO(start.Add(time.Duration(offset) * time.Microsecond)),
				Checks:       ag.checks,
				UptimePct:    uptimePct(ag.up, ag.checks),
				AvgLatencyMS: ag.avg,
			}
		}
		return core.JSON(w, 200, out)
	}
}

type summaryBody struct {
	Monitors      int64    `json:"monitors"`
	Up            int64    `json:"up"`
	Down          int64    `json:"down"`
	Unknown       int64    `json:"unknown"`
	OpenIncidents int64    `json:"open_incidents"`
	UptimePct24h  *float64 `json:"uptime_pct_24h"`
}

func summary(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		rows, err := a.DB.Query(ctx, "SELECT status, count(*)::bigint FROM monitors GROUP BY status")
		if err != nil {
			return err
		}
		defer rows.Close()
		var b summaryBody
		for rows.Next() {
			var status string
			var n int64
			if err := rows.Scan(&status, &n); err != nil {
				return err
			}
			b.Monitors += n
			switch status {
			case "up":
				b.Up = n
			case "down":
				b.Down = n
			case "unknown":
				b.Unknown = n
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		now := utcnow()
		var checks, up int64
		if err := a.DB.QueryRow(ctx, `SELECT count(*)::bigint,
			(count(*) FILTER (WHERE ok))::bigint
			FROM check_results WHERE ts >= $1 AND ts <= $2`, now.Add(-24*time.Hour), now).
			Scan(&checks, &up); err != nil {
			return err
		}
		if err := a.DB.QueryRow(ctx, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL").Scan(&b.OpenIncidents); err != nil {
			return err
		}
		b.UptimePct24h = uptimePct(up, checks)
		return core.JSON(w, 200, b)
	}
}
