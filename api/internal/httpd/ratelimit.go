package httpd

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

const maxBuckets = 10_000

type bucket struct {
	tokens float64
	last   time.Time
}

// limiter is a token bucket per client.
// shortcut: in process memory, so N API replicas allow N times the limit; share it if that ever matters.
type limiter struct {
	mu      sync.Mutex
	perMin  float64
	buckets map[string]bucket
}

func (l *limiter) take(key string, now time.Time) (ok bool, left float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, seen := l.buckets[key]
	if !seen {
		b = bucket{l.perMin, now}
	}
	b.tokens = min(l.perMin, b.tokens+now.Sub(b.last).Minutes()*l.perMin)
	b.last = now
	if ok = b.tokens >= 1; ok {
		b.tokens--
	}
	if !seen && len(l.buckets) >= maxBuckets {
		// A bucket idle for a minute is full again, so forgetting it changes nothing.
		for k, v := range l.buckets {
			if now.Sub(v.last) > time.Minute {
				delete(l.buckets, k)
			}
		}
		if len(l.buckets) >= maxBuckets {
			clear(l.buckets)
		}
	}
	l.buckets[key] = b
	return ok, b.tokens
}

func rateLimit(perMin int, next http.Handler) http.Handler {
	if perMin <= 0 {
		return next
	}
	l := &limiter{perMin: float64(perMin), buckets: map[string]bucket{}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/api/healthz" || p == "/api/readyz" || strings.HasPrefix(p, "/api/push/") {
			next.ServeHTTP(w, r)
			return
		}
		ok, left := l.take(clientIP(r), time.Now())
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(int(left)))
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil((1-left)*60/l.perMin))))
			core.WriteError(w, 429, "rate limit exceeded")
			return
		}
		next.ServeHTTP(w, r)
	})
}
