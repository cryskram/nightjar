package export

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

var utcnow = core.Now

var resultFields = []string{"ts", "monitor_id", "monitor_name", "ok", "latency_ms", "status_code", "error"}
var incidentFields = []string{"id", "monitor_id", "monitor_name", "started_at", "resolved_at",
	"duration_s", "cause", "acknowledged"}

func Register(a *core.App) {
	a.Handle("GET /api/monitors/{id}/results", listResults(a))
	a.Handle("GET /api/export/results", exportResults(a))
	a.Handle("GET /api/export/incidents", exportIncidents(a))
}

// floatString always keeps a decimal point, so a CSV column stays one type.
func floatString(f float64) string {
	if f == 0 {
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	a := math.Abs(f)
	if a >= 1e-4 && a < 1e16 {
		s := strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	return strconv.FormatFloat(f, 'e', -1, 64)
}

func floatCell(v *float64) string {
	if v == nil {
		return ""
	}
	return floatString(*v)
}

func intCell(v *int) string {
	if v == nil {
		return ""
	}
	return strconv.Itoa(*v)
}

func boolCell(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func textCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
		return "'" + s
	}
	return s
}

func textPtrCell(s *string) string {
	if s == nil {
		return ""
	}
	return textCell(*s)
}

type resultOut struct {
	ID         int      `json:"id"`
	TS         string   `json:"ts"`
	OK         bool     `json:"ok"`
	LatencyMS  *float64 `json:"latency_ms"`
	StatusCode *int     `json:"status_code"`
	Error      *string  `json:"error"`
}

func listResults(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		limit, err := core.QueryInt(r, "limit", 50, 1, 1000)
		if err != nil {
			return err
		}
		ctx := r.Context()
		if _, err := core.GetMonitor(ctx, a.DB, id); err != nil {
			return err
		}
		rows, err := a.DB.Query(ctx, `SELECT id, ts, ok, latency_ms, status_code, error
			FROM check_results WHERE monitor_id = $1
			ORDER BY ts DESC, id DESC LIMIT $2`, id, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		out := []resultOut{}
		for rows.Next() {
			var row resultOut
			var ts time.Time
			if err := rows.Scan(&row.ID, &ts, &row.OK, &row.LatencyMS, &row.StatusCode, &row.Error); err != nil {
				return err
			}
			row.TS = core.ISO(ts)
			out = append(out, row)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return core.JSON(w, 200, out)
	}
}

func exportFormat(r *http.Request) (string, error) {
	format := "csv"
	if r.URL.Query().Has("format") {
		format = r.URL.Query().Get("format")
	}
	if format != "csv" && format != "json" {
		return "", core.Err(422, "format must be csv or json")
	}
	return format, nil
}

func queryIntPtr(r *http.Request, name string) (*int, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil, core.Err(422, "%s must be an integer", name)
	}
	return &n, nil
}

type resultExport struct {
	TS          string   `json:"ts"`
	MonitorID   int      `json:"monitor_id"`
	MonitorName string   `json:"monitor_name"`
	OK          bool     `json:"ok"`
	LatencyMS   *float64 `json:"latency_ms"`
	StatusCode  *int     `json:"status_code"`
	Error       *string  `json:"error"`
}

func exportResults(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		monitorID, err := queryIntPtr(r, "monitor_id")
		if err != nil {
			return err
		}
		since, err := core.QueryTime(r, "since")
		if err != nil {
			return err
		}
		until, err := core.QueryTime(r, "until")
		if err != nil {
			return err
		}
		format, err := exportFormat(r)
		if err != nil {
			return err
		}
		args := []any{}
		where := ""
		if monitorID != nil {
			args = append(args, *monitorID)
			where += fmt.Sprintf(" AND r.monitor_id = $%d", len(args))
		}
		if since != nil {
			args = append(args, *since)
			where += fmt.Sprintf(" AND r.ts >= $%d", len(args))
		}
		if until != nil {
			args = append(args, *until)
			where += fmt.Sprintf(" AND r.ts <= $%d", len(args))
		}
		query := `SELECT r.ts, r.monitor_id, m.name, r.ok, r.latency_ms, r.status_code, r.error
			FROM check_results r JOIN monitors m ON r.monitor_id = m.id
			WHERE true` + where + ` ORDER BY r.ts DESC, r.id DESC`
		ctx := r.Context()
		rows, err := a.DB.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		if format == "json" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(200)
			if _, err := w.Write([]byte("[")); err != nil {
				return err
			}
			first := true
			for rows.Next() {
				var ts time.Time
				var row resultExport
				if err := rows.Scan(&ts, &row.MonitorID, &row.MonitorName, &row.OK,
					&row.LatencyMS, &row.StatusCode, &row.Error); err != nil {
					return err
				}
				row.TS = core.ISO(ts)
				b, err := json.Marshal(row)
				if err != nil {
					return err
				}
				if !first {
					if _, err := w.Write([]byte(",")); err != nil {
						return err
					}
				}
				first = false
				if _, err := w.Write(b); err != nil {
					return err
				}
			}
			if err := rows.Err(); err != nil {
				return err
			}
			_, err := w.Write([]byte("]"))
			return err
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="results.csv"`)
		w.WriteHeader(200)
		cw := csv.NewWriter(w)
		cw.UseCRLF = true
		if err := cw.Write(resultFields); err != nil {
			return err
		}
		for rows.Next() {
			var ts time.Time
			var monitorIDOut int
			var name string
			var ok bool
			var lat *float64
			var sc *int
			var e *string
			if err := rows.Scan(&ts, &monitorIDOut, &name, &ok, &lat, &sc, &e); err != nil {
				return err
			}
			rec := []string{core.ISO(ts), strconv.Itoa(monitorIDOut), textCell(name),
				boolCell(ok), floatCell(lat), intCell(sc), textPtrCell(e)}
			if err := cw.Write(rec); err != nil {
				return err
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		cw.Flush()
		return cw.Error()
	}
}

type incidentExport struct {
	ID           int     `json:"id"`
	MonitorID    int     `json:"monitor_id"`
	MonitorName  string  `json:"monitor_name"`
	StartedAt    string  `json:"started_at"`
	ResolvedAt   *string `json:"resolved_at"`
	DurationS    float64 `json:"duration_s"`
	Cause        *string `json:"cause"`
	Acknowledged bool    `json:"acknowledged"`
}

func exportIncidents(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		format, err := exportFormat(r)
		if err != nil {
			return err
		}
		ctx := r.Context()
		rows, err := a.DB.Query(ctx, `SELECT i.id, i.monitor_id, m.name, i.started_at, i.resolved_at, i.cause, i.acknowledged
			FROM incidents i JOIN monitors m ON i.monitor_id = m.id
			ORDER BY i.started_at DESC, i.id DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		if format == "json" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(200)
			if _, err := w.Write([]byte("[")); err != nil {
				return err
			}
			first := true
			for rows.Next() {
				var row incidentExport
				var started time.Time
				var resolved *time.Time
				if err := rows.Scan(&row.ID, &row.MonitorID, &row.MonitorName, &started,
					&resolved, &row.Cause, &row.Acknowledged); err != nil {
					return err
				}
				row.StartedAt = core.ISO(started)
				end := utcnow()
				if resolved != nil {
					s := core.ISO(*resolved)
					row.ResolvedAt = &s
					end = *resolved
				}
				row.DurationS = end.Sub(started).Seconds()
				b, err := json.Marshal(row)
				if err != nil {
					return err
				}
				if !first {
					if _, err := w.Write([]byte(",")); err != nil {
						return err
					}
				}
				first = false
				if _, err := w.Write(b); err != nil {
					return err
				}
			}
			if err := rows.Err(); err != nil {
				return err
			}
			_, err := w.Write([]byte("]"))
			return err
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="incidents.csv"`)
		w.WriteHeader(200)
		cw := csv.NewWriter(w)
		cw.UseCRLF = true
		if err := cw.Write(incidentFields); err != nil {
			return err
		}
		for rows.Next() {
			var id, monitorID int
			var name string
			var started time.Time
			var resolved *time.Time
			var cause *string
			var acked bool
			if err := rows.Scan(&id, &monitorID, &name, &started, &resolved, &cause, &acked); err != nil {
				return err
			}
			end := utcnow()
			resolvedCell := ""
			if resolved != nil {
				resolvedCell = core.ISO(*resolved)
				end = *resolved
			}
			duration := end.Sub(started).Seconds()
			rec := []string{strconv.Itoa(id), strconv.Itoa(monitorID), textCell(name),
				core.ISO(started), resolvedCell, floatString(duration), textPtrCell(cause), boolCell(acked)}
			if err := cw.Write(rec); err != nil {
				return err
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		cw.Flush()
		return cw.Error()
	}
}
