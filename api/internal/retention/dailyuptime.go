package retention

import (
	"context"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

var utcnow = core.Now

// Rollup refreshes today and yesterday and fills older days that have no totals.
func Rollup(ctx context.Context, q core.Q, now time.Time) error {
	today := now.UTC().Format("2006-01-02")
	_, err := q.Exec(ctx, `WITH bounds AS (
			SELECT min(ts) AS oldest FROM check_results
		), days AS (
			SELECT d::date AS day
			FROM bounds,
			     generate_series(
			       (bounds.oldest AT TIME ZONE 'UTC')::date::timestamp,
			       $1::date::timestamp,
			       interval '1 day'
			     ) AS d
			WHERE d::date = $1::date
			   OR d::date = $1::date - 1
			   OR NOT EXISTS (SELECT 1 FROM daily_uptime u WHERE u.day = d::date)
		), counts AS (
			SELECT c.monitor_id, days.day,
			       count(*)::int AS checks,
			       (count(*) FILTER (WHERE c.ok))::int AS up
			FROM days
			JOIN check_results c
			  ON c.ts >= (days.day::timestamp AT TIME ZONE 'UTC')
			 AND c.ts < ((days.day + 1)::timestamp AT TIME ZONE 'UTC')
			GROUP BY c.monitor_id, days.day
		)
		INSERT INTO daily_uptime (monitor_id, day, checks, up)
		SELECT monitor_id, day, checks, up FROM counts
		ON CONFLICT (monitor_id, day) DO UPDATE
		SET checks = EXCLUDED.checks, up = EXCLUDED.up
		WHERE EXCLUDED.checks >= daily_uptime.checks`, today)
	return err
}
