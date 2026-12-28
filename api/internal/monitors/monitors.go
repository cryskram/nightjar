// Package monitors holds the monitor CRUD API and validation shared by other features.
package monitors

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cryskram/nightjar/internal/core"
)

// Types are the monitor types an owner can create.
var Types = map[string]bool{"http": true, "tcp": true, "dns": true, "ssl": true, "push": true}

// ValidateTarget checks target for the monitor type and returns it normalized.
func ValidateTarget(typ, target string) (string, error) {
	target = strings.TrimSpace(target)
	switch typ {
	case "http":
		if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
			return "", core.Err(422, "http target must start with http:// or https://")
		}
	case "tcp":
		i := strings.LastIndex(target, ":")
		if i <= 0 {
			return "", core.Err(422, "tcp target must be host:port")
		}
		port, err := strconv.Atoi(target[i+1:])
		if err != nil {
			return "", core.Err(422, "tcp port must be a number")
		}
		if port < 1 || port > 65535 {
			return "", core.Err(422, "tcp port must be 1-65535")
		}
	case "ssl":
		if target == "" {
			return "", core.Err(422, "ssl target must be host or host:port")
		}
		if strings.Contains(target, ":") {
			i := strings.LastIndex(target, ":")
			port, err := strconv.Atoi(target[i+1:])
			if err != nil {
				return "", core.Err(422, "ssl port must be a number")
			}
			if i == 0 || port < 1 || port > 65535 {
				return "", core.Err(422, "ssl port must be 1-65535")
			}
		}
	case "dns":
		if target == "" {
			return "", core.Err(422, "dns target must be a hostname")
		}
	case "push":
		if target == "" {
			return "push", nil
		}
	}
	return target, nil
}

// FinalizePush copies config and gives push monitors a token and a grace_s default. A config that does not
// mention the token keeps the one in old, because jobs already call that URL. An empty token makes a new one.
func FinalizePush(typ string, config, old map[string]any) map[string]any {
	out := make(map[string]any, len(config)+2)
	for k, v := range config {
		out[k] = v
	}
	if typ != "push" {
		return out
	}
	if _, ok := out["token"]; !ok {
		out["token"] = old["token"]
	}
	if t, ok := out["token"].(string); !ok || t == "" {
		out["token"] = newToken()
	}
	if _, ok := out["grace_s"]; !ok {
		out["grace_s"] = 60
	}
	return out
}

func newToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Validate checks a monitor's fields and normalizes its target.
func Validate(m *core.Monitor) error {
	if n := utf8.RuneCountInString(m.Name); n < 1 || n > 200 {
		return core.Err(422, "name must be 1-200 characters")
	}
	if !Types[m.Type] {
		return core.Err(422, "type must be http, tcp, dns, ssl or push")
	}
	target, err := ValidateTarget(m.Type, m.Target)
	if err != nil {
		return err
	}
	if utf8.RuneCountInString(target) > 2000 {
		return core.Err(422, "target must be at most 2000 characters")
	}
	m.Target = target
	if m.IntervalS < 10 {
		return core.Err(422, "interval_s must be at least 10")
	}
	if !(m.TimeoutS > 0 && m.TimeoutS <= 60) {
		return core.Err(422, "timeout_s must be greater than 0 and at most 60")
	}
	return nil
}

// Insert stores a new monitor, assigning its id, status and created_at.
func Insert(ctx context.Context, q core.Q, m *core.Monitor) error {
	m.Status = "unknown"
	m.CreatedAt = core.Now()
	if m.Config == nil {
		m.Config = map[string]any{}
	}
	return q.QueryRow(ctx, `INSERT INTO monitors
		(name, type, target, interval_s, timeout_s, enabled, config, status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		m.Name, m.Type, m.Target, m.IntervalS, m.TimeoutS, m.Enabled, m.Config, m.Status, m.CreatedAt).Scan(&m.ID)
}

// Save stores the editable fields of an existing monitor and returns the new row. A resumed push monitor
// gets a full interval to report: its last heartbeat dates from before the pause.
func Save(ctx context.Context, q core.Q, m *core.Monitor) (core.Monitor, error) {
	return core.One[core.Monitor](ctx, q, `UPDATE monitors SET name = $2, type = $3, target = $4, interval_s = $5,
		timeout_s = $6, enabled = $7, config = $8,
		last_checked_at = CASE WHEN type = 'push' AND $7 AND NOT enabled THEN $9 ELSE last_checked_at END
		WHERE id = $1 RETURNING `+core.MonitorCols,
		m.ID, m.Name, m.Type, m.Target, m.IntervalS, m.TimeoutS, m.Enabled, m.Config, core.Now())
}

func Register(a *core.App) {
	a.Handle("GET /api/monitors", list(a))
	a.Handle("POST /api/monitors", create(a))
	a.Handle("GET /api/monitors/{id}", get(a))
	a.Handle("PATCH /api/monitors/{id}", update(a))
	a.Handle("DELETE /api/monitors/{id}", remove(a))
	a.Handle("POST /api/monitors/{id}/pause", toggle(a, false))
	a.Handle("POST /api/monitors/{id}/resume", toggle(a, true))
}

type createInput struct {
	Name      string         `json:"name"`
	Type      string         `json:"type"`
	Target    string         `json:"target"`
	IntervalS int            `json:"interval_s"`
	TimeoutS  float64        `json:"timeout_s"`
	Enabled   bool           `json:"enabled"`
	Config    map[string]any `json:"config"`
}

type updateInput struct {
	Name      *string         `json:"name"`
	Type      *string         `json:"type"`
	Target    *string         `json:"target"`
	IntervalS *int            `json:"interval_s"`
	TimeoutS  *float64        `json:"timeout_s"`
	Enabled   *bool           `json:"enabled"`
	Config    *map[string]any `json:"config"`
}

func list(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		enabled, err := core.QueryBool(r, "enabled")
		if err != nil {
			return err
		}
		query := "SELECT " + core.MonitorCols + " FROM monitors"
		var args []any
		var where []string
		if enabled != nil {
			args = append(args, *enabled)
			where = append(where, fmt.Sprintf("enabled = $%d", len(args)))
		}
		if vals, ok := r.URL.Query()["type"]; ok && len(vals) > 0 {
			args = append(args, vals[0])
			where = append(where, fmt.Sprintf("type = $%d", len(args)))
		}
		if len(where) > 0 {
			query += " WHERE " + strings.Join(where, " AND ")
		}
		monitors, err := core.All[core.Monitor](r.Context(), a.DB, query+" ORDER BY id", args...)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, monitors)
	}
}

func create(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		in := createInput{IntervalS: 60, TimeoutS: 10, Enabled: true, Config: map[string]any{}}
		if err := core.Decode(w, r, &in); err != nil {
			return err
		}
		if in.Config == nil {
			return core.Err(422, "config must be an object")
		}
		m := core.Monitor{
			Name: in.Name, Type: in.Type, Target: in.Target, IntervalS: in.IntervalS,
			TimeoutS: in.TimeoutS, Enabled: in.Enabled, Config: in.Config,
		}
		if err := Validate(&m); err != nil {
			return err
		}
		m.Config = FinalizePush(m.Type, m.Config, nil)
		if err := Insert(r.Context(), a.DB, &m); err != nil {
			return err
		}
		return core.JSON(w, 201, m)
	}
}

func get(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		m, err := core.GetMonitor(r.Context(), a.DB, id)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, m)
	}
}

func update(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		var in updateInput
		if err := core.Decode(w, r, &in); err != nil {
			return err
		}
		m, err := core.GetMonitor(r.Context(), a.DB, id)
		if err != nil {
			return err
		}
		if in.Name != nil {
			m.Name = *in.Name
		}
		if in.Type != nil {
			m.Type = *in.Type
		}
		if in.Target != nil {
			m.Target = *in.Target
		}
		if in.IntervalS != nil {
			m.IntervalS = *in.IntervalS
		}
		if in.TimeoutS != nil {
			m.TimeoutS = *in.TimeoutS
		}
		if in.Enabled != nil {
			m.Enabled = *in.Enabled
		}
		old := m.Config
		if in.Config != nil {
			m.Config = *in.Config
		}
		if err := Validate(m); err != nil {
			return err
		}
		m.Config = FinalizePush(m.Type, m.Config, old)
		updated, err := Save(r.Context(), a.DB, m)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, updated)
	}
}

func remove(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		if _, err := core.GetMonitor(r.Context(), a.DB, id); err != nil {
			return err
		}
		if _, err := a.DB.Exec(r.Context(), "DELETE FROM monitors WHERE id = $1", id); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	}
}

func toggle(a *core.App, enabled bool) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		m, err := core.GetMonitor(r.Context(), a.DB, id)
		if err != nil {
			return err
		}
		m.Enabled = enabled
		updated, err := Save(r.Context(), a.DB, m)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, updated)
	}
}
