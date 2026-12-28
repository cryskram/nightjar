// Package checks registers the http, tcp, dns and ssl monitor check types.
package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

func Register(a *core.App) {
	a.Checks["http"] = checkHTTP
	a.Checks["tcp"] = checkTCP
	a.Checks["dns"] = checkDNS
	a.Checks["ssl"] = checkSSL
}

func latencyMS(start time.Time) *float64 {
	ms := float64(time.Since(start)) / float64(time.Millisecond)
	return &ms
}

func timeoutError(m *core.Monitor) string { return fmt.Sprintf("timeout after %.1fs", m.TimeoutS) }

// withTimeout derives the context every check honours for its whole run.
func withTimeout(ctx context.Context, m *core.Monitor) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, m.Timeout())
}

func isTimeout(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx.Err() == context.DeadlineExceeded {
		return true
	}
	type timeout interface{ Timeout() bool }
	var t timeout
	return errors.As(err, &t) && t.Timeout()
}

// configString reads a string config value, falling back when absent or empty.
func configString(cfg map[string]any, key, fallback string) string {
	if v, ok := cfg[key]; ok && v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
		if _, isStr := v.(string); !isStr {
			return fmt.Sprint(v)
		}
	}
	return fallback
}

// configFloat reads a numeric config value. JSON numbers arrive as float64.
func configFloat(cfg map[string]any, key string, fallback float64) float64 {
	v, ok := cfg[key]
	if !ok {
		return fallback
	}
	if f, ok := numValue(v); ok {
		return f
	}
	return fallback
}

func numValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func normDNS(s string) string { return strings.ToLower(strings.TrimSpace(strings.TrimRight(s, "."))) }
