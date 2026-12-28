package core

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
)

// Column lists for SELECT and RETURNING, matching the structs below.
const (
	MonitorCols  = "id, name, type, target, interval_s, timeout_s, enabled, config, status, last_checked_at, created_at"
	IncidentCols = "id, monitor_id, started_at, resolved_at, cause, acknowledged"
	ChannelCols  = "id, name, type, config, enabled, created_at"
)

type Monitor struct {
	ID            int            `db:"id" json:"id"`
	Name          string         `db:"name" json:"name"`
	Type          string         `db:"type" json:"type"`
	Target        string         `db:"target" json:"target"`
	IntervalS     int            `db:"interval_s" json:"interval_s"`
	TimeoutS      float64        `db:"timeout_s" json:"timeout_s"`
	Enabled       bool           `db:"enabled" json:"enabled"`
	Config        map[string]any `db:"config" json:"config"`
	Status        string         `db:"status" json:"status"`
	LastCheckedAt *time.Time     `db:"last_checked_at" json:"last_checked_at"`
	CreatedAt     time.Time      `db:"created_at" json:"created_at"`
}

// IsPublic is the SQL condition for monitors on the public page. The text "true" is not the switch.
const IsPublic = "enabled AND json_typeof(config->'public') = 'boolean' AND config->>'public' = 'true'"

// Current is the stored status, or unknown once checks have stopped arriving.
func (m *Monitor) Current(now time.Time) string {
	if m.Type == "push" && m.Status == "down" {
		return "down" // the sweep records silence once, not every interval
	}
	if m.LastCheckedAt == nil || now.Sub(*m.LastCheckedAt) > time.Duration(3*m.IntervalS+60)*time.Second {
		return "unknown"
	}
	return m.Status
}

// Pct is the uptime percentage with two decimals, nil without checks. It is 100 only when nothing failed.
func Pct(up, checks int) *float64 {
	if checks == 0 {
		return nil
	}
	p := math.Round(float64(up)*10000/float64(checks)) / 100
	if up < checks {
		p = min(p, 99.99)
	}
	return &p
}

func (m *Monitor) Timeout() time.Duration { return time.Duration(m.TimeoutS * float64(time.Second)) }

type Incident struct {
	ID           int        `db:"id" json:"id"`
	MonitorID    int        `db:"monitor_id" json:"monitor_id"`
	StartedAt    time.Time  `db:"started_at" json:"started_at"`
	ResolvedAt   *time.Time `db:"resolved_at" json:"resolved_at"`
	Cause        *string    `db:"cause" json:"cause"`
	Acknowledged bool       `db:"acknowledged" json:"acknowledged"`
}

// DurationS is how long the incident lasted, or has lasted so far.
func (i *Incident) DurationS(now time.Time) float64 {
	if i.ResolvedAt != nil {
		now = *i.ResolvedAt
	}
	return now.Sub(i.StartedAt).Seconds()
}

type Channel struct {
	ID        int            `db:"id" json:"id"`
	Name      string         `db:"name" json:"name"`
	Type      string         `db:"type" json:"type"`
	Config    map[string]any `db:"config" json:"config"`
	Enabled   bool           `db:"enabled" json:"enabled"`
	CreatedAt time.Time      `db:"created_at" json:"created_at"`
}

// Outcome is what a check returns. A failed check has OK false and an Error to show the owner.
type Outcome struct {
	OK         bool
	LatencyMS  *float64
	StatusCode *int
	Error      string
}

// GetMonitor returns a 404 error when the monitor does not exist.
func GetMonitor(ctx context.Context, q Q, id int) (*Monitor, error) {
	m, err := One[Monitor](ctx, q, "SELECT "+MonitorCols+" FROM monitors WHERE id = $1", id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, Err(404, "monitor not found")
	}
	return &m, err
}
