// Package notify holds the incident notifiers (webhook, Slack, email) and the channel CRUD API.
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cryskram/nightjar/internal/core"
	"github.com/jackc/pgx/v5"
)

type deliveryRow struct {
	ID        int       `db:"id" json:"id"`
	ChannelID int       `db:"channel_id" json:"channel_id"`
	Event     string    `db:"event" json:"event"`
	OK        bool      `db:"ok" json:"ok"`
	Error     *string   `db:"error" json:"error"`
	TS        time.Time `db:"ts" json:"ts"`
}

// Register installs the three notifiers, the /api/channels routes, and the incident dispatcher.
func Register(a *core.App) {
	a.Notifiers["webhook"] = sendWebhook
	a.Notifiers["slack"] = sendSlack
	a.Notifiers["email"] = sendEmail

	a.Handle("GET /api/channels", func(w http.ResponseWriter, r *http.Request) error {
		enabled, err := core.QueryBool(r, "enabled")
		if err != nil {
			return err
		}
		sql := "SELECT " + core.ChannelCols + " FROM notification_channels WHERE true"
		args := []any{}
		if enabled != nil {
			args = append(args, *enabled)
			sql += fmt.Sprintf(" AND enabled = $%d", len(args))
		}
		if r.URL.Query().Has("type") {
			args = append(args, r.URL.Query().Get("type"))
			sql += fmt.Sprintf(" AND type = $%d", len(args))
		}
		channels, err := core.All[core.Channel](r.Context(), a.DB, sql+" ORDER BY id", args...)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, channels)
	})

	a.Handle("POST /api/channels", func(w http.ResponseWriter, r *http.Request) error {
		var in channelIn
		if err := core.Decode(w, r, &in); err != nil {
			return err
		}
		if in.Name == nil {
			return core.Err(422, "name is required")
		}
		if err := checkName(*in.Name); err != nil {
			return err
		}
		if in.Type == nil {
			return core.Err(422, "type is required")
		}
		config, isObject := in.config()
		if err := validateAgainst(a, *in.Type, config, isObject); err != nil {
			return err
		}
		enabled := true
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		c := &core.Channel{Name: *in.Name, Type: *in.Type, Config: config, Enabled: enabled}
		if err := insertRow(r.Context(), a.DB, c); err != nil {
			return err
		}
		return core.JSON(w, 201, c)
	})

	a.Handle("GET /api/channels/{id}", func(w http.ResponseWriter, r *http.Request) error {
		c, err := getChannel(r.Context(), a, r)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, c)
	})

	a.Handle("PATCH /api/channels/{id}", func(w http.ResponseWriter, r *http.Request) error {
		c, err := getChannel(r.Context(), a, r)
		if err != nil {
			return err
		}
		var in channelPatch
		if err := core.Decode(w, r, &in); err != nil {
			return err
		}
		out := *c
		if in.Name != nil {
			if err := checkName(*in.Name); err != nil {
				return err
			}
			out.Name = *in.Name
		}
		effectiveType := c.Type
		if in.Type != nil {
			effectiveType = *in.Type
		}
		effectiveConfig := c.Config
		configIsObject := true
		if in.Config != nil {
			cfg, ok := decodeConfig(in.Config)
			effectiveConfig, configIsObject = cfg, ok
		}
		if err := validateAgainst(a, effectiveType, effectiveConfig, configIsObject); err != nil {
			return err
		}
		out.Type = effectiveType
		if in.Config != nil {
			out.Config = effectiveConfig
		}
		if in.Enabled != nil {
			out.Enabled = *in.Enabled
		}
		updated, err := core.One[core.Channel](r.Context(), a.DB, `UPDATE notification_channels
			SET name = $2, type = $3, config = $4, enabled = $5 WHERE id = $1
			RETURNING `+core.ChannelCols, out.ID, out.Name, out.Type, out.Config, out.Enabled)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, &updated)
	})

	a.Handle("DELETE /api/channels/{id}", func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		tag, err := a.DB.Exec(r.Context(), "DELETE FROM notification_channels WHERE id = $1", id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return core.Err(404, "channel not found")
		}
		w.WriteHeader(204)
		return nil
	})

	a.Handle("POST /api/channels/{id}/test", func(w http.ResponseWriter, r *http.Request) error {
		c, err := getChannel(r.Context(), a, r)
		if err != nil {
			return err
		}
		now := core.Now()
		message := map[string]any{
			"event":   "test",
			"monitor": map[string]any{"id": 0, "name": "test", "type": "http", "target": "https://example.com"},
			"incident": map[string]any{
				"id": 0, "started_at": iso(now), "resolved_at": nil, "cause": "test notification",
			},
			"text": "[TEST] " + c.Name,
		}
		ok, errStr, err := deliverOne(r.Context(), a, a.DB, c, "test", message)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, map[string]any{"ok": ok, "error": errStr})
	})

	a.Handle("GET /api/channels/{id}/deliveries", func(w http.ResponseWriter, r *http.Request) error {
		c, err := getChannel(r.Context(), a, r)
		if err != nil {
			return err
		}
		rows, err := core.All[deliveryRow](r.Context(), a.DB, `SELECT id, channel_id, event, ok, error, ts
			FROM notification_log WHERE channel_id = $1 ORDER BY ts DESC, id DESC LIMIT 50`, c.ID)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, rows)
	})

	a.OnIncident(func(ctx context.Context, q core.Q, event string, m *core.Monitor, i *core.Incident) error {
		for _, sup := range a.Suppressors {
			suppressed, err := sup(ctx, q, m)
			if err != nil {
				slog.Error("suppressor failed", "err", err)
				continue
			}
			if suppressed {
				return nil
			}
		}
		channels, err := core.All[core.Channel](ctx, q,
			"SELECT "+core.ChannelCols+" FROM notification_channels WHERE enabled ORDER BY id")
		if err != nil {
			return err
		}
		if len(channels) == 0 {
			return nil
		}
		message := buildMessage(event, m, i)
		for j := range channels {
			if _, _, err := deliverOne(ctx, a, q, &channels[j], event, message); err != nil {
				slog.Error("delivery not stored", "channel", channels[j].ID, "err", err)
			}
		}
		return nil
	})
}

type channelIn struct {
	Name    *string         `json:"name"`
	Type    *string         `json:"type"`
	Config  json.RawMessage `json:"config"`
	Enabled *bool           `json:"enabled"`
}

type channelPatch struct {
	Name    *string         `json:"name"`
	Type    *string         `json:"type"`
	Config  json.RawMessage `json:"config"`
	Enabled *bool           `json:"enabled"`
}

// config returns the decoded config ({} when absent) and whether the JSON value was an object.
func (in *channelIn) config() (map[string]any, bool) {
	if in.Config == nil {
		return map[string]any{}, true
	}
	return decodeConfig(in.Config)
}

func decodeConfig(raw json.RawMessage) (map[string]any, bool) {
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil || config == nil {
		return nil, false
	}
	return config, true
}

func checkName(name string) error {
	if n := utf8.RuneCountInString(name); n < 1 || n > 200 {
		return core.Err(422, "name must be between 1 and 200 characters")
	}
	return nil
}

func getChannel(ctx context.Context, a *core.App, r *http.Request) (*core.Channel, error) {
	id, err := core.PathID(r)
	if err != nil {
		return nil, err
	}
	c, err := core.One[core.Channel](ctx, a.DB, "SELECT "+core.ChannelCols+" FROM notification_channels WHERE id = $1", id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, core.Err(404, "channel not found")
	}
	if err != nil {
		return nil, err
	}
	if c.Config == nil {
		c.Config = map[string]any{}
	}
	return &c, nil
}

// ValidateChannel checks a channel type and its config.
func ValidateChannel(typ string, config map[string]any) error {
	known := map[string]bool{"webhook": true, "slack": true, "email": true}
	return validate(typ, config, config != nil, known[typ])
}

func validateAgainst(a *core.App, typ string, config map[string]any, isObject bool) error {
	_, known := a.Notifiers[typ]
	return validate(typ, config, isObject, known)
}

func validate(typ string, config map[string]any, isObject, known bool) error {
	if !known {
		return core.Err(422, "unknown channel type: %s", typ)
	}
	if !isObject {
		return core.Err(422, "config must be an object")
	}
	switch typ {
	case "webhook":
		url, _ := config["url"].(string)
		if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
			return core.Err(422, "webhook channel requires config.url starting with http:// or https://")
		}
	case "slack":
		url, _ := config["webhook_url"].(string)
		if strings.TrimSpace(url) == "" {
			return core.Err(422, "slack channel requires config.webhook_url")
		}
	case "email":
		to, _ := config["to"].(string)
		if !strings.Contains(to, "@") {
			return core.Err(422, "email channel requires config.to containing '@'")
		}
	}
	return nil
}

// InsertChannel validates c and inserts it, filling in its ID and CreatedAt.
func InsertChannel(ctx context.Context, q core.Q, c *core.Channel) error {
	if err := ValidateChannel(c.Type, c.Config); err != nil {
		return err
	}
	if err := checkName(c.Name); err != nil {
		return err
	}
	return insertRow(ctx, q, c)
}

func insertRow(ctx context.Context, q core.Q, c *core.Channel) error {
	if c.Config == nil {
		c.Config = map[string]any{}
	}
	row, err := core.One[core.Channel](ctx, q, `INSERT INTO notification_channels (name, type, config, enabled, created_at)
		VALUES ($1, $2, $3, $4, $5) RETURNING `+core.ChannelCols, c.Name, c.Type, c.Config, c.Enabled, core.Now())
	if err != nil {
		return err
	}
	*c = row
	if c.Config == nil {
		c.Config = map[string]any{}
	}
	return nil
}

// buildMessage is the incident event payload every notifier receives.
func buildMessage(event string, m *core.Monitor, i *core.Incident) map[string]any {
	state := "RECOVERED"
	if event == core.IncidentOpened {
		state = "DOWN"
	}
	text := fmt.Sprintf("[%s] %s (%s)", state, m.Name, m.Target)
	var cause any
	if i.Cause != nil {
		cause = *i.Cause
	}
	if i.Cause != nil && *i.Cause != "" && state == "DOWN" {
		text += ": " + *i.Cause
	}
	var startedAt, resolvedAt any
	if !i.StartedAt.IsZero() {
		startedAt = iso(i.StartedAt)
	}
	if i.ResolvedAt != nil {
		resolvedAt = iso(*i.ResolvedAt)
	}
	return map[string]any{
		"event": event,
		"monitor": map[string]any{
			"id": m.ID, "name": m.Name, "type": m.Type, "target": m.Target,
		},
		"incident": map[string]any{
			"id": i.ID, "started_at": startedAt, "resolved_at": resolvedAt, "cause": cause,
		},
		"text": text,
	}
}

// iso formats a time like Python's datetime.isoformat() for a UTC instant.
func iso(t time.Time) string {
	t = t.UTC()
	if t.Nanosecond() == 0 {
		return t.Format("2006-01-02T15:04:05+00:00")
	}
	return t.Format("2006-01-02T15:04:05.000000+00:00")
}

// deliverOne sends to one channel and stores the outcome; a failed send is not an error.
func deliverOne(ctx context.Context, a *core.App, q core.Q, c *core.Channel, event string, message map[string]any) (bool, any, error) {
	ok := true
	var errStr any
	if notifier, exists := a.Notifiers[c.Type]; !exists {
		ok = false
		errStr = "unknown notifier: " + c.Type
	} else if err := notifier(ctx, c.Config, message); err != nil {
		ok = false
		errStr = err.Error()
	}
	err := core.Tx(ctx, q, func(q core.Q) error {
		_, err := q.Exec(ctx, `INSERT INTO notification_log (channel_id, event, ok, error, ts)
			VALUES ($1, $2, $3, $4, $5)`, c.ID, event, ok, errStr, core.Now())
		return err
	})
	return ok, errStr, err
}
