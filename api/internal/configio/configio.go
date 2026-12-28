// Package configio exports and imports monitors and notification channels as YAML.
package configio

import (
	"bytes"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/cryskram/nightjar/internal/core"
	"github.com/cryskram/nightjar/internal/monitors"
	"github.com/cryskram/nightjar/internal/notify"
	"go.yaml.in/yaml/v3"
)

var monitorTypes = map[string]bool{"http": true, "tcp": true, "dns": true, "ssl": true, "push": true}

type exportMonitor struct {
	Name      string         `yaml:"name"`
	Type      string         `yaml:"type"`
	Target    string         `yaml:"target"`
	IntervalS int            `yaml:"interval_s"`
	TimeoutS  float64        `yaml:"timeout_s"`
	Enabled   bool           `yaml:"enabled"`
	Config    map[string]any `yaml:"config"`
}

type exportChannel struct {
	Name    string         `yaml:"name"`
	Type    string         `yaml:"type"`
	Config  map[string]any `yaml:"config"`
	Enabled bool           `yaml:"enabled"`
}

type exportDoc struct {
	Monitors []exportMonitor `yaml:"monitors"`
	Channels []exportChannel `yaml:"channels"`
}

type section struct {
	Created   []string `json:"created"`
	Updated   []string `json:"updated"`
	Deleted   []string `json:"deleted"`
	Unchanged []string `json:"unchanged"`
}

type importResult struct {
	Monitors section `json:"monitors"`
	Channels section `json:"channels"`
}

// Register mounts the config export and import routes.
func Register(a *core.App) {
	a.Handle("GET /api/config/export", exportConfig(a))
	a.Handle("POST /api/config/import", importConfig(a))
}

func exportConfig(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		ms, err := core.All[core.Monitor](ctx, a.DB,
			"SELECT "+core.MonitorCols+" FROM monitors ORDER BY name, id")
		if err != nil {
			return err
		}
		cs, err := core.All[core.Channel](ctx, a.DB,
			"SELECT "+core.ChannelCols+" FROM notification_channels ORDER BY name, id")
		if err != nil {
			return err
		}
		doc := exportDoc{Monitors: make([]exportMonitor, 0, len(ms)), Channels: make([]exportChannel, 0, len(cs))}
		for _, m := range ms {
			cfg := m.Config
			if cfg == nil {
				cfg = map[string]any{}
			}
			doc.Monitors = append(doc.Monitors, exportMonitor{
				Name: m.Name, Type: m.Type, Target: m.Target, IntervalS: m.IntervalS,
				TimeoutS: m.TimeoutS, Enabled: m.Enabled, Config: cfg,
			})
		}
		for _, c := range cs {
			cfg := c.Config
			if cfg == nil {
				cfg = map[string]any{}
			}
			doc.Channels = append(doc.Channels, exportChannel{
				Name: c.Name, Type: c.Type, Config: cfg, Enabled: c.Enabled,
			})
		}
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(doc); err != nil {
			return err
		}
		if err := enc.Close(); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/x-yaml")
		w.WriteHeader(200)
		_, err = w.Write(buf.Bytes())
		return err
	}
}

// normalize turns YAML values into JSON-safe values: maps are always map[string]any.
func normalize(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalize(val)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = normalize(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = normalize(val)
		}
		return out
	default:
		return v
	}
}

func strictInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case uint64:
		if n > math.MaxInt {
			return 0, false
		}
		return int(n), true
	}
	return 0, false
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float64:
		return n, true
	case float32:
		return float64(n), true
	}
	return 0, false
}

// same compares values by meaning: numbers ignore int/float spelling, maps ignore key order.
func same(a, b any) bool {
	if fa, ok := number(a); ok {
		if fb, ok := number(b); ok {
			return fa == fb
		}
		return false
	}
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok {
			return false
		}
		if len(x) != len(y) {
			return false
		}
		for k, xv := range x {
			yv, ok := y[k]
			if !ok || !same(xv, yv) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !same(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func pyValue(v any) string {
	if v == nil {
		return "None"
	}
	return fmt.Sprint(v)
}

func validateMonitorRaw(i int, item any) (map[string]any, error) {
	m, ok := item.(map[string]any)
	if !ok {
		return nil, core.Err(422, "monitor[%d]: monitor must be an object", i)
	}
	typVal, hasType := m["type"]
	typ, isString := typVal.(string)
	if !hasType || !isString || !monitorTypes[typ] {
		types := make([]string, 0, len(monitorTypes))
		for t := range monitorTypes {
			types = append(types, t)
		}
		sort.Strings(types)
		return nil, core.Err(422, "monitor[%d]: monitor type must be one of ['%s'], got %s",
			i, strings.Join(types, "', '"), pyValue(typVal))
	}
	target := ""
	if v, present := m["target"]; present {
		s, ok := v.(string)
		if !ok {
			return nil, core.Err(422, "monitor[%d]: monitor target must be text", i)
		}
		target = s
	}
	if typ != "push" && strings.TrimSpace(target) == "" {
		return nil, core.Err(422, "monitor[%d]: monitor target must be non-empty (except push)", i)
	}
	if v, present := m["interval_s"]; present {
		n, ok := strictInt(v)
		if !ok || n < 10 {
			return nil, core.Err(422, "monitor[%d]: monitor interval_s must be an integer >= 10", i)
		}
	}
	if v, present := m["timeout_s"]; present {
		if _, ok := number(v); !ok {
			return nil, core.Err(422, "monitor[%d]: monitor timeout_s must be a number", i)
		}
	}
	if v, present := m["enabled"]; present {
		if _, ok := v.(bool); !ok {
			return nil, core.Err(422, "monitor[%d]: monitor enabled must be true or false", i)
		}
	}
	if v, present := m["config"]; present {
		if _, ok := v.(map[string]any); !ok {
			return nil, core.Err(422, "monitor[%d]: monitor config must be an object", i)
		}
	}
	return m, nil
}

func validateChannelRaw(i int, item any) (map[string]any, error) {
	c, ok := item.(map[string]any)
	if !ok {
		return nil, core.Err(422, "channel[%d]: channel must be an object", i)
	}
	if v, present := c["type"]; present {
		if _, ok := v.(string); !ok {
			return nil, core.Err(422, "channel[%d]: channel type must be text", i)
		}
	}
	if v, present := c["enabled"]; present {
		if _, ok := v.(bool); !ok {
			return nil, core.Err(422, "channel[%d]: channel enabled must be true or false", i)
		}
	}
	if v, present := c["config"]; present {
		if _, ok := v.(map[string]any); !ok {
			return nil, core.Err(422, "channel[%d]: channel config must be an object", i)
		}
	}
	return c, nil
}

func channelNameOK(name string) error {
	if n := utf8.RuneCountInString(name); n < 1 || n > 200 {
		return core.Err(422, "name must be between 1 and 200 characters")
	}
	return nil
}

type monitorPlan struct {
	create bool
	update bool
	name   string
	m      core.Monitor
}

type channelPlan struct {
	create bool
	update bool
	name   string
	c      core.Channel
}

func importConfig(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		dryRun, err := core.QueryBool(r, "dry_run")
		if err != nil {
			return err
		}
		prune, err := core.QueryBool(r, "prune")
		if err != nil {
			return err
		}
		body, err := core.Body(w, r)
		if err != nil {
			return err
		}
		var raw any
		if err := yaml.Unmarshal(body, &raw); err != nil {
			return core.Err(422, "invalid YAML: %v", err)
		}
		root, ok := normalize(raw).(map[string]any)
		if !ok {
			return core.Err(422, "YAML root must be an object")
		}
		monitorsData := []any{}
		if v, present := root["monitors"]; present {
			list, ok := v.([]any)
			if !ok {
				return core.Err(422, "monitors must be a list")
			}
			monitorsData = list
		}
		channelsData := []any{}
		if v, present := root["channels"]; present {
			list, ok := v.([]any)
			if !ok {
				return core.Err(422, "channels must be a list")
			}
			channelsData = list
		}

		monitorItems := make([]map[string]any, len(monitorsData))
		for i, item := range monitorsData {
			m, err := validateMonitorRaw(i, item)
			if err != nil {
				return err
			}
			monitorItems[i] = m
		}
		channelItems := make([]map[string]any, len(channelsData))
		for i, item := range channelsData {
			c, err := validateChannelRaw(i, item)
			if err != nil {
				return err
			}
			channelItems[i] = c
		}

		result := importResult{
			Monitors: section{Created: []string{}, Updated: []string{}, Deleted: []string{}, Unchanged: []string{}},
			Channels: section{Created: []string{}, Updated: []string{}, Deleted: []string{}, Unchanged: []string{}},
		}
		ctx := r.Context()
		err = core.Tx(ctx, a.DB, func(q core.Q) error {
			existingMonitors, err := core.All[core.Monitor](ctx, q,
				"SELECT "+core.MonitorCols+" FROM monitors ORDER BY name, id")
			if err != nil {
				return err
			}
			existingChannels, err := core.All[core.Channel](ctx, q,
				"SELECT "+core.ChannelCols+" FROM notification_channels ORDER BY name, id")
			if err != nil {
				return err
			}
			monitorByName := map[string]*core.Monitor{}
			for i := range existingMonitors {
				monitorByName[existingMonitors[i].Name] = &existingMonitors[i]
			}
			channelByName := map[string]*core.Channel{}
			for i := range existingChannels {
				channelByName[existingChannels[i].Name] = &existingChannels[i]
			}

			seenMonitor := map[string]bool{}
			monitorPlans := make([]monitorPlan, 0, len(monitorItems))
			for i, item := range monitorItems {
				nameVal, present := item["name"]
				name, isString := nameVal.(string)
				if !present || !isString || name == "" {
					return core.Err(422, "each monitor must have a non-empty name")
				}
				if seenMonitor[name] {
					return core.Err(422, "duplicate monitor name: %s", name)
				}
				seenMonitor[name] = true

				var cand core.Monitor
				existing := monitorByName[name]
				if existing != nil {
					cand = *existing
				} else {
					cand = core.Monitor{Name: name, Type: "http", Target: "", IntervalS: 60, TimeoutS: 10, Enabled: true, Config: map[string]any{}}
				}
				if v, ok := item["type"]; ok {
					cand.Type = v.(string)
				}
				if v, ok := item["target"]; ok {
					cand.Target = v.(string)
				}
				if v, ok := item["interval_s"]; ok {
					n, _ := strictInt(v)
					cand.IntervalS = n
				}
				if v, ok := item["timeout_s"]; ok {
					f, _ := number(v)
					cand.TimeoutS = f
				}
				if v, ok := item["enabled"]; ok {
					cand.Enabled = v.(bool)
				}
				if v, ok := item["config"]; ok {
					cand.Config = v.(map[string]any)
				}
				if err := monitors.Validate(&cand); err != nil {
					return core.Err(422, "monitor[%d]: %v", i, err)
				}
				cand.Config = monitors.FinalizePush(cand.Type, cand.Config)
				if existing == nil {
					monitorPlans = append(monitorPlans, monitorPlan{create: true, name: name, m: cand})
					result.Monitors.Created = append(result.Monitors.Created, name)
					continue
				}
				changed := false
				if _, ok := item["type"]; ok && existing.Type != cand.Type {
					changed = true
				}
				if _, ok := item["target"]; ok && existing.Target != cand.Target {
					changed = true
				}
				if _, ok := item["interval_s"]; ok && existing.IntervalS != cand.IntervalS {
					changed = true
				}
				if _, ok := item["timeout_s"]; ok && !same(existing.TimeoutS, cand.TimeoutS) {
					changed = true
				}
				if _, ok := item["enabled"]; ok && existing.Enabled != cand.Enabled {
					changed = true
				}
				if _, ok := item["config"]; ok && !same(existing.Config, cand.Config) {
					changed = true
				}
				if changed {
					monitorPlans = append(monitorPlans, monitorPlan{update: true, name: name, m: cand})
					result.Monitors.Updated = append(result.Monitors.Updated, name)
				} else {
					result.Monitors.Unchanged = append(result.Monitors.Unchanged, name)
				}
			}

			seenChannel := map[string]bool{}
			channelPlans := make([]channelPlan, 0, len(channelItems))
			for i, item := range channelItems {
				nameVal, present := item["name"]
				name, isString := nameVal.(string)
				if !present || !isString || name == "" {
					return core.Err(422, "each channel must have a non-empty name")
				}
				if seenChannel[name] {
					return core.Err(422, "duplicate channel name: %s", name)
				}
				seenChannel[name] = true

				var cand core.Channel
				existing := channelByName[name]
				if existing != nil {
					cand = *existing
				} else {
					cand = core.Channel{Name: name, Type: "webhook", Config: map[string]any{}, Enabled: true}
				}
				if cand.Config == nil {
					cand.Config = map[string]any{}
				}
				if v, ok := item["type"]; ok {
					cand.Type = v.(string)
				}
				if v, ok := item["config"]; ok {
					cand.Config = v.(map[string]any)
				}
				if v, ok := item["enabled"]; ok {
					cand.Enabled = v.(bool)
				}
				if err := channelNameOK(name); err != nil {
					return core.Err(422, "channel[%d]: %v", i, err)
				}
				if err := notify.ValidateChannel(cand.Type, cand.Config); err != nil {
					return core.Err(422, "channel[%d]: %v", i, err)
				}
				if existing == nil {
					channelPlans = append(channelPlans, channelPlan{create: true, name: name, c: cand})
					result.Channels.Created = append(result.Channels.Created, name)
					continue
				}
				changed := false
				if _, ok := item["type"]; ok && existing.Type != cand.Type {
					changed = true
				}
				if _, ok := item["config"]; ok && !same(existing.Config, cand.Config) {
					changed = true
				}
				if _, ok := item["enabled"]; ok && existing.Enabled != cand.Enabled {
					changed = true
				}
				if changed {
					channelPlans = append(channelPlans, channelPlan{update: true, name: name, c: cand})
					result.Channels.Updated = append(result.Channels.Updated, name)
				} else {
					result.Channels.Unchanged = append(result.Channels.Unchanged, name)
				}
			}

			var deleteMonitors []core.Monitor
			var deleteChannels []core.Channel
			if prune != nil && *prune {
				for _, m := range existingMonitors {
					if !seenMonitor[m.Name] {
						deleteMonitors = append(deleteMonitors, m)
						result.Monitors.Deleted = append(result.Monitors.Deleted, m.Name)
					}
				}
				for _, c := range existingChannels {
					if !seenChannel[c.Name] {
						deleteChannels = append(deleteChannels, c)
						result.Channels.Deleted = append(result.Channels.Deleted, c.Name)
					}
				}
			}

			if dryRun != nil && *dryRun {
				return nil
			}
			for _, p := range monitorPlans {
				m := p.m
				if p.create {
					if err := monitors.Insert(ctx, q, &m); err != nil {
						return err
					}
				} else if p.update {
					if _, err := q.Exec(ctx, `UPDATE monitors SET type = $2, target = $3, interval_s = $4,
						timeout_s = $5, enabled = $6, config = $7 WHERE id = $1`,
						m.ID, m.Type, m.Target, m.IntervalS, m.TimeoutS, m.Enabled, m.Config); err != nil {
						return err
					}
				}
			}
			for _, p := range channelPlans {
				c := p.c
				if p.create {
					if err := notify.InsertChannel(ctx, q, &c); err != nil {
						return err
					}
				} else if p.update {
					if _, err := q.Exec(ctx, `UPDATE notification_channels SET type = $2, config = $3, enabled = $4
						WHERE id = $1`, c.ID, c.Type, c.Config, c.Enabled); err != nil {
						return err
					}
				}
			}
			for _, m := range deleteMonitors {
				if _, err := q.Exec(ctx, "DELETE FROM monitors WHERE id = $1", m.ID); err != nil {
					return err
				}
			}
			for _, c := range deleteChannels {
				if _, err := q.Exec(ctx, "DELETE FROM notification_channels WHERE id = $1", c.ID); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		return core.JSON(w, 200, result)
	}
}
