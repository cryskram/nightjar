// Package metrics serves Prometheus text exposition (version 0.0.4), hand-written with no client library.
//
// Monitor state comes from the DB; HTTP counters live in this process' memory.
package metrics

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

const contentType = "text/plain; version=0.0.4; charset=utf-8"

var methods = map[string]bool{
	"GET": true, "HEAD": true, "POST": true, "PUT": true, "PATCH": true,
	"DELETE": true, "CONNECT": true, "OPTIONS": true, "TRACE": true,
}

type key struct {
	method string
	status string
}

type entry struct {
	count int64
	sum   float64
}

var (
	mu       sync.Mutex
	counters = map[key]*entry{}
)

// Count records one handled HTTP request. It is safe for concurrent use and is
// called by the httpd middleware. Only standard HTTP methods keep their
// own label; anything else is counted as "OTHER" so a client cannot create
// endless series.
func Count(method string, status int, d time.Duration) {
	if !methods[method] {
		method = "OTHER"
	}
	k := key{method, strconv.Itoa(status)}
	mu.Lock()
	e := counters[k]
	if e == nil {
		e = &entry{}
		counters[k] = e
	}
	e.count++
	e.sum += d.Seconds()
	mu.Unlock()
}

func escapeLabel(v string) string {
	v = strings.ReplaceAll(v, "\\", "\\\\")
	v = strings.ReplaceAll(v, "\"", "\\\"")
	v = strings.ReplaceAll(v, "\n", "\\n")
	return v
}

func num(v float64) string {
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s
}

func Register(a *core.App) {
	a.Handle("GET /api/metrics", func(w http.ResponseWriter, r *http.Request) error {
		type monitor struct {
			ID            int        `db:"id"`
			Name          string     `db:"name"`
			Type          string     `db:"type"`
			Status        string     `db:"status"`
			LastCheckedAt *time.Time `db:"last_checked_at"`
			LatencyMS     *float64   `db:"latency_ms"`
		}
		ctx := r.Context()
		monitors, err := core.All[monitor](ctx, a.DB, `
			SELECT m.id, m.name, m.type, CASE WHEN m.enabled THEN m.status ELSE 'unknown' END AS status, m.last_checked_at, l.latency_ms
			FROM monitors m
			LEFT JOIN LATERAL (
				SELECT latency_ms FROM check_results
				WHERE monitor_id = m.id AND ok
				ORDER BY ts DESC, id DESC
				LIMIT 1
			) l ON true
			ORDER BY m.id`)
		if err != nil {
			return err
		}
		var openIncidents int64
		if err := a.DB.QueryRow(ctx, `SELECT count(*) FROM incidents i
			JOIN monitors m ON m.id = i.monitor_id WHERE i.resolved_at IS NULL AND m.enabled`).Scan(&openIncidents); err != nil {
			return err
		}

		var b strings.Builder
		line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
		help := func(name, text string) { line("# HELP %s %s", name, text) }
		typ := func(name, kind string) { line("# TYPE %s %s", name, kind) }
		labels := make([]string, len(monitors))
		for i, m := range monitors {
			labels[i] = fmt.Sprintf(`{id="%d",name="%s",type="%s"}`, m.ID, escapeLabel(m.Name), escapeLabel(m.Type))
		}

		help("nightjar_monitor_up", "1 when the monitor is up, 0 when it is down (unknown and paused monitors are omitted).")
		typ("nightjar_monitor_up", "gauge")
		for i, m := range monitors {
			if m.Status == "up" {
				line("nightjar_monitor_up%s 1", labels[i])
			} else if m.Status == "down" {
				line("nightjar_monitor_up%s 0", labels[i])
			}
		}

		help("nightjar_monitor_latency_ms", "Latency of the latest successful check, in milliseconds.")
		typ("nightjar_monitor_latency_ms", "gauge")
		for i, m := range monitors {
			if m.LatencyMS != nil {
				line("nightjar_monitor_latency_ms%s %s", labels[i], num(*m.LatencyMS))
			}
		}

		help("nightjar_monitor_last_check_timestamp_seconds", "Unix timestamp of the monitor's last check.")
		typ("nightjar_monitor_last_check_timestamp_seconds", "gauge")
		for i, m := range monitors {
			if m.LastCheckedAt != nil {
				line("nightjar_monitor_last_check_timestamp_seconds%s %s", labels[i], num(float64(m.LastCheckedAt.UnixMicro())/1e6))
			}
		}

		help("nightjar_open_incidents", "Number of incidents that are still open.")
		typ("nightjar_open_incidents", "gauge")
		line("nightjar_open_incidents %d", openIncidents)

		help("nightjar_monitors_total", "Number of monitors.")
		typ("nightjar_monitors_total", "gauge")
		line("nightjar_monitors_total %d", len(monitors))

		mu.Lock()
		keys := make([]key, 0, len(counters))
		snapshot := make(map[key]entry, len(counters))
		for k, e := range counters {
			keys = append(keys, k)
			snapshot[k] = *e
		}
		mu.Unlock()
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].method != keys[j].method {
				return keys[i].method < keys[j].method
			}
			return keys[i].status < keys[j].status
		})

		help("nightjar_http_requests_total", "HTTP requests handled by this process, by method and status.")
		typ("nightjar_http_requests_total", "counter")
		for _, k := range keys {
			line("nightjar_http_requests_total{method=\"%s\",status=\"%s\"} %d", escapeLabel(k.method), k.status, snapshot[k].count)
		}

		help("nightjar_http_request_duration_seconds", "Time spent handling HTTP requests, by method and status.")
		typ("nightjar_http_request_duration_seconds", "summary")
		for _, k := range keys {
			line("nightjar_http_request_duration_seconds_sum{method=\"%s\",status=\"%s\"} %s", escapeLabel(k.method), k.status, num(snapshot[k].sum))
		}
		for _, k := range keys {
			line("nightjar_http_request_duration_seconds_count{method=\"%s\",status=\"%s\"} %d", escapeLabel(k.method), k.status, snapshot[k].count)
		}

		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(http.StatusOK)
		_, err = w.Write([]byte(b.String()))
		return err
	})
}
