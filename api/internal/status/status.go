// Package status serves the public status. Never expose targets, config or raw errors here.
package status

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cryskram/nightjar/internal/core"
	"github.com/cryskram/nightjar/internal/traffic"
)

const (
	days     = 90
	stepS    = 600
	steps    = 24 * 3600 / stepS
	cacheFor = 5 * time.Second
)

type day struct {
	Date      string   `json:"date"`
	UptimePct *float64 `json:"uptime_pct"`
	Visits    *int     `json:"visits"`
}

// step is ten minutes of checks: MS is null when none succeeded.
type step struct {
	MS     *int `json:"ms"`
	Failed int  `json:"failed"`
}

type site struct {
	ID            int        `json:"id"`
	Name          string     `json:"name"`
	URL           *string    `json:"url"`
	Status        string     `json:"status"`
	LastCheckedAt *time.Time `json:"last_checked_at"`
	LatencyMS     *int       `json:"latency_ms"`
	Uptime24h     *float64   `json:"uptime_24h"`
	Uptime90d     *float64   `json:"uptime_90d"`
	CountsVisits  bool       `json:"counts_visits"`
	Days          []day      `json:"days"`
	Response24h   []step     `json:"response_24h"`
	InMaintenance bool       `json:"in_maintenance"`
}

type incident struct {
	ID          int        `json:"id"`
	MonitorID   int        `json:"monitor_id"`
	MonitorName string     `json:"monitor_name"`
	StartedAt   time.Time  `json:"started_at"`
	ResolvedAt  *time.Time `json:"resolved_at"`
	DurationS   float64    `json:"duration_s"`
}

type page struct {
	Overall         string     `json:"overall"`
	UpdatedAt       time.Time  `json:"updated_at"`
	ResponseStart   time.Time  `json:"response_start"`
	ResponseStepS   int        `json:"response_step_s"`
	Monitors        []*site    `json:"monitors"`
	OpenIncidents   []incident `json:"open_incidents"`
	RecentIncidents []incident `json:"recent_incidents"`
}

// Register mounts GET /api/status. The answer is cached briefly, so public traffic cannot load the database.
func Register(a *core.App) {
	var mu sync.Mutex
	var body []byte
	var made time.Time
	a.Handle("GET /api/status", func(w http.ResponseWriter, r *http.Request) error {
		mu.Lock()
		if time.Since(made) > cacheFor {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
			p, err := build(ctx, a.DB, core.Now())
			cancel()
			if err == nil {
				body, err = json.Marshal(p)
			}
			if err != nil {
				mu.Unlock()
				return err
			}
			made = time.Now()
		}
		b := body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=5")
		_, err := w.Write(b)
		return err
	})
}

func pct(checks, up int) *float64 {
	if checks == 0 {
		return nil
	}
	p := math.Round(float64(up)*10000/float64(checks)) / 100
	return &p
}

// current is the stored status, or unknown once checks have stopped arriving.
func current(m *core.Monitor, now time.Time) string {
	if m.LastCheckedAt == nil || now.Sub(*m.LastCheckedAt) > time.Duration(3*m.IntervalS+60)*time.Second {
		return "unknown"
	}
	return m.Status
}

func overall(sites []*site) string {
	down, unknown := 0, len(sites) == 0
	for _, s := range sites {
		if s.Status == "down" {
			down++
		}
		unknown = unknown || s.Status == "unknown"
	}
	switch {
	case down > 0 && down*2 >= len(sites):
		return "major_outage"
	case down > 0:
		return "degraded"
	case unknown:
		return "unknown"
	}
	return "operational"
}

func publicURL(m *core.Monitor) *string {
	u, _ := m.Config["url"].(string)
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
		return &u
	}
	return nil
}

func build(ctx context.Context, q core.Q, now time.Time) (*page, error) {
	midnight := now.Truncate(24 * time.Hour)
	first := midnight.AddDate(0, 0, -(days - 1))
	firstStep := now.Unix()/stepS - (steps - 1)

	monitors, err := core.All[core.Monitor](ctx, q, "SELECT "+core.MonitorCols+` FROM monitors
		WHERE enabled AND config->>'public' = 'true' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	p := &page{UpdatedAt: now, ResponseStart: time.Unix(firstStep*stepS, 0).UTC(), ResponseStepS: stepS, Monitors: []*site{}}
	sites := map[int]*site{}
	ids := []int{}
	checks90, up90 := map[int]int{}, map[int]int{}
	for i := range monitors {
		m := &monitors[i]
		if public, ok := m.Config["public"].(bool); !ok || !public {
			continue // the text "true" is not the switch
		}
		s := &site{ID: m.ID, Name: m.Name, URL: publicURL(m), Status: current(m, now), LastCheckedAt: m.LastCheckedAt,
			CountsVisits: traffic.SiteTag(m) != "", Days: make([]day, days), Response24h: make([]step, steps)}
		for d := range s.Days {
			s.Days[d].Date = first.AddDate(0, 0, d).Format(time.DateOnly)
		}
		sites[m.ID], ids = s, append(ids, m.ID)
		p.Monitors = append(p.Monitors, s)
	}
	p.Overall = overall(p.Monitors)

	type dayRow struct {
		MonitorID  int       `db:"monitor_id"`
		Day        time.Time `db:"day"`
		Checks, Up int
	}
	// Today comes from the raw checks, because the stored totals can be five minutes old.
	uptime, err := core.All[dayRow](ctx, q, `
		SELECT monitor_id, day, checks, up FROM daily_uptime WHERE monitor_id = ANY($1) AND day >= $2::date AND day < $3::date
		UNION ALL
		SELECT monitor_id, $3::date, count(*)::int, (count(*) FILTER (WHERE ok))::int FROM check_results
		WHERE monitor_id = ANY($1) AND ts >= $3::timestamptz AND ts <= $4 GROUP BY monitor_id`, ids, first, midnight, now)
	if err != nil {
		return nil, err
	}
	for _, u := range uptime {
		sites[u.MonitorID].Days[int(u.Day.Sub(first).Hours()/24)].UptimePct = pct(u.Checks, u.Up)
		checks90[u.MonitorID] += u.Checks
		up90[u.MonitorID] += u.Up
	}
	type visitRow struct {
		MonitorID int       `db:"monitor_id"`
		Day       time.Time `db:"day"`
		Visits    int
	}
	visits, err := core.All[visitRow](ctx, q, `SELECT monitor_id, day, visits FROM daily_visits
		WHERE monitor_id = ANY($1) AND day BETWEEN $2::date AND $3::date`, ids, first, midnight)
	if err != nil {
		return nil, err
	}
	for _, v := range visits {
		sites[v.MonitorID].Days[int(v.Day.Sub(first).Hours()/24)].Visits = &v.Visits
	}

	type stepRow struct {
		MonitorID      int   `db:"monitor_id"`
		Step           int64 `db:"step"`
		Checks, Failed int
		Timed          int
		Total          float64
	}
	responses, err := core.All[stepRow](ctx, q, `
		SELECT monitor_id, floor(extract(epoch FROM ts) / $4)::bigint AS step, count(*)::int AS checks,
		       (count(*) FILTER (WHERE NOT ok))::int AS failed, (count(latency_ms) FILTER (WHERE ok))::int AS timed,
		       coalesce(sum(latency_ms) FILTER (WHERE ok), 0) AS total
		FROM check_results WHERE monitor_id = ANY($1) AND ts >= $2 AND ts <= $3 GROUP BY 1, 2`,
		ids, now.Add(-24*time.Hour), now, stepS)
	if err != nil {
		return nil, err
	}
	type sum struct {
		checks, failed, timed int
		total                 float64
	}
	last24h := map[int]sum{}
	for _, s := range responses {
		t := last24h[s.MonitorID]
		last24h[s.MonitorID] = sum{t.checks + s.Checks, t.failed + s.Failed, t.timed + s.Timed, t.total + s.Total}
		if i := s.Step - firstStep; i >= 0 && i < steps {
			b := &sites[s.MonitorID].Response24h[i]
			b.Failed, b.MS = s.Failed, average(s.Total, s.Timed)
		}
	}
	for id, s := range sites {
		t := last24h[id]
		s.LatencyMS, s.Uptime24h, s.Uptime90d = average(t.total, t.timed), pct(t.checks, t.checks-t.failed), pct(checks90[id], up90[id])
	}

	quiet, err := core.All[struct {
		MonitorID *int `db:"monitor_id"`
	}](ctx, q, "SELECT monitor_id FROM maintenance_windows WHERE starts_at <= $1 AND ends_at > $1", now)
	if err != nil {
		return nil, err
	}
	for _, m := range quiet {
		for id, s := range sites {
			s.InMaintenance = s.InMaintenance || m.MonitorID == nil || *m.MonitorID == id
		}
	}
	if p.OpenIncidents, err = incidents(ctx, q, sites, now, "resolved_at IS NULL ORDER BY started_at DESC, id DESC", ids); err != nil {
		return nil, err
	}
	p.RecentIncidents, err = incidents(ctx, q, sites, now, "resolved_at >= $2 ORDER BY resolved_at DESC, id DESC LIMIT 10", ids, first)
	return p, err
}

func average(total float64, n int) *int {
	if n == 0 {
		return nil
	}
	ms := int(math.Round(total / float64(n)))
	return &ms
}

func incidents(ctx context.Context, q core.Q, sites map[int]*site, now time.Time, where string, args ...any) ([]incident, error) {
	rows, err := core.All[core.Incident](ctx, q, "SELECT "+core.IncidentCols+" FROM incidents WHERE monitor_id = ANY($1) AND "+where, args...)
	if err != nil {
		return nil, err
	}
	out := make([]incident, len(rows))
	for i, r := range rows {
		out[i] = incident{r.ID, r.MonitorID, sites[r.MonitorID].Name, r.StartedAt, r.ResolvedAt, r.DurationS(now)}
	}
	return out, nil
}
