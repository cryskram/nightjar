package httpd

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

type auditEntry struct {
	ID         int       `db:"id" json:"id"`
	TS         time.Time `db:"ts" json:"ts"`
	Method     string    `db:"method" json:"method"`
	Path       string    `db:"path" json:"path"`
	StatusCode int       `db:"status_code" json:"status_code"`
	Actor      *string   `db:"actor" json:"actor"`
	ClientIP   string    `db:"client_ip" json:"client_ip"`
	DurationMS float64   `db:"duration_ms" json:"duration_ms"`
}

func registerAudit(a *core.App) {
	a.Handle("GET /api/audit", func(w http.ResponseWriter, r *http.Request) error {
		limit, err := core.QueryInt(r, "limit", 100, 1, 1000)
		if err != nil {
			return err
		}
		rows, err := core.All[auditEntry](r.Context(), a.DB, `
			SELECT id, ts, method, path, status_code, actor, client_ip, duration_ms FROM audit_log
			WHERE ($1 = '' OR method = $1) AND starts_with(path, $2) ORDER BY ts DESC, id DESC LIMIT $3`,
			strings.ToUpper(r.URL.Query().Get("method")), r.URL.Query().Get("path_prefix"), limit)
		if err != nil {
			return err
		}
		return core.JSON(w, 200, rows)
	})
	a.Job("audit prune", 24*time.Hour, func(ctx context.Context, q core.Q) error {
		days := core.EnvInt("AUDIT_RETENTION_DAYS", 90)
		if days < 1 {
			days = 90
		}
		_, err := q.Exec(ctx, "DELETE FROM audit_log WHERE ts < $1", core.Now().AddDate(0, 0, -days))
		return err
	})
}

// audit stores every request that can change something, except those without a valid key:
// they changed nothing, and storing them would let strangers fill the disk. The access log has them.
func audit(a *core.App, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		switch r.Method {
		case "POST", "PUT", "PATCH", "DELETE":
		default:
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/push/") {
			return
		}
		in := info(r)
		if in.status == 401 {
			return
		}
		// The change already happened, so record it even when the client has gone.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		_, err := a.DB.Exec(ctx, `INSERT INTO audit_log (ts, method, path, status_code, actor, client_ip, duration_ms)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, core.Now(), r.Method, core.Clip(r.URL.Path, 2000), in.status, in.keyName,
			core.Clip(clientIP(r), 255), float64(time.Since(start).Microseconds())/1000)
		if err != nil {
			slog.Error("audit entry not stored", "err", err)
		}
	})
}
