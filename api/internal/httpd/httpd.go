// Package httpd wraps the API routes with rate limiting, access logs, the audit log and API keys.
package httpd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/cryskram/nightjar/internal/core"
	"github.com/cryskram/nightjar/internal/metrics"
)

// request carries what one middleware learns and another needs.
type request struct {
	status  int
	keyName *string
}

type ctxKey struct{}

func info(r *http.Request) *request { return r.Context().Value(ctxKey{}).(*request) }

type recorder struct {
	http.ResponseWriter
	info *request
}

func (w *recorder) WriteHeader(status int) {
	w.info.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Register mounts the key, audit and health routes.
func Register(a *core.App) {
	registerKeys(a)
	registerAudit(a)
	a.Handle("GET /api/healthz", func(w http.ResponseWriter, r *http.Request) error {
		return core.JSON(w, 200, map[string]string{"status": "ok"})
	})
	a.Handle("GET /api/readyz", func(w http.ResponseWriter, r *http.Request) error {
		if err := a.DB.Ping(r.Context()); err != nil {
			return core.JSON(w, 503, map[string]string{"status": "not_ready", "db": err.Error()})
		}
		return core.JSON(w, 200, map[string]string{"status": "ready", "db": "ok"})
	})
	a.Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { core.WriteError(w, 404, "not found") })
}

// Handler is the complete API: the routes on a.Mux behind every middleware.
func Handler(a *core.App) http.Handler {
	return rateLimit(core.EnvInt("RATE_LIMIT_PER_MIN", 600), access(audit(a, requireKey(a, a.Mux))))
}

var requestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func access(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get("X-Request-ID")
		if !requestID.MatchString(id) {
			b := make([]byte, 16)
			rand.Read(b)
			id = hex.EncodeToString(b)
		}
		w.Header().Set("X-Request-ID", id)
		in := &request{status: 200}
		next.ServeHTTP(&recorder{w, in}, r.WithContext(context.WithValue(r.Context(), ctxKey{}, in)))
		took := time.Since(start)
		metrics.Count(r.Method, in.status, took)
		if r.URL.Path != "/api/healthz" && r.URL.Path != "/api/readyz" {
			slog.Info("request", "request_id", id, "method", r.Method, "path", r.URL.Path,
				"status", in.status, "duration_ms", float64(took.Microseconds())/1000, "client", clientIP(r))
		}
	})
}

// clientIP is the visitor's address as reported by the proxy in front of Nightjar.
func clientIP(r *http.Request) string {
	// Set NIGHTJAR_CLIENT_IP_HEADER (e.g. CF-Connecting-IP) only when every request passes through that proxy.
	if h := core.Env("NIGHTJAR_CLIENT_IP_HEADER", ""); h != "" {
		if v := strings.TrimSpace(r.Header.Get(h)); v != "" {
			return v
		}
	}
	if f := r.Header.Values("X-Forwarded-For"); len(f) > 0 {
		// The last hop is the one our own proxy appended; earlier ones are client-controlled.
		hops := strings.Split(f[len(f)-1], ",")
		return strings.TrimSpace(hops[len(hops)-1])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
