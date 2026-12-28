package httpd

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cryskram/nightjar/internal/core"
	"github.com/jackc/pgx/v5"
)

const keyCols = "id, name, prefix, created_at, last_used_at, revoked"

type apiKey struct {
	ID         int        `db:"id" json:"id"`
	Name       string     `db:"name" json:"name"`
	Prefix     string     `db:"prefix" json:"prefix"`
	CreatedAt  time.Time  `db:"created_at" json:"created_at"`
	LastUsedAt *time.Time `db:"last_used_at" json:"last_used_at"`
	Revoked    bool       `db:"revoked" json:"revoked"`
}

func hash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// Mint stores a new key and returns its secret, which is never readable again.
func Mint(ctx context.Context, q core.Q, name string) (id int, key string, err error) {
	if name = strings.TrimSpace(name); name == "" || utf8.RuneCountInString(name) > 200 {
		return 0, "", core.Err(422, "name must be 1 to 200 characters")
	}
	b := make([]byte, 24)
	rand.Read(b)
	key = "nj_" + base64.RawURLEncoding.EncodeToString(b)
	err = q.QueryRow(ctx, `INSERT INTO api_keys (name, prefix, key_hash, created_at, revoked)
		VALUES ($1, $2, $3, $4, false) RETURNING id`, name, key[:8], hash(key), core.Now()).Scan(&id)
	return id, key, err
}

func registerKeys(a *core.App) {
	a.Handle("GET /api/api-keys", func(w http.ResponseWriter, r *http.Request) error {
		keys, err := core.All[apiKey](r.Context(), a.DB, "SELECT "+keyCols+" FROM api_keys ORDER BY id")
		if err != nil {
			return err
		}
		return core.JSON(w, 200, keys)
	})
	a.Handle("POST /api/api-keys", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name string `json:"name"`
		}
		if err := core.Decode(w, r, &in); err != nil {
			return err
		}
		id, key, err := Mint(r.Context(), a.DB, in.Name)
		if err != nil {
			return err
		}
		return core.JSON(w, 201, map[string]any{"id": id, "name": strings.TrimSpace(in.Name), "key": key})
	})
	a.Handle("DELETE /api/api-keys/{id}", func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		tag, err := a.DB.Exec(r.Context(), "UPDATE api_keys SET revoked = true WHERE id = $1", id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return core.Err(404, "API key not found")
		}
		w.WriteHeader(204)
		return nil
	})
}

// needsKey: only the status page, the health check and push URLs (which carry their own secret) are public.
func needsKey(path string) bool {
	if path == "/api/status" || path == "/api/healthz" {
		return false
	}
	token, push := strings.CutPrefix(path, "/api/push/")
	return !push || strings.Contains(token, "/")
}

var badge = regexp.MustCompile(`^/api/monitors/(\d{1,9})/(badge|status)\.svg$`)

// publicBadge lets a README show a badge without a key, for monitors on the public page only.
func publicBadge(ctx context.Context, q core.Q, path string) bool {
	m := badge.FindStringSubmatch(path)
	if m == nil {
		return false
	}
	id, _ := strconv.Atoi(m[1])
	var public bool
	err := q.QueryRow(ctx, "SELECT enabled AND config->>'public' = 'true' FROM monitors WHERE id = $1", id).Scan(&public)
	return err == nil && public
}

func authenticate(ctx context.Context, q core.Q, key string) (*string, error) {
	if key == "" {
		return nil, nil
	}
	var id int
	var name string
	var stale bool
	// Looking up a SHA-256 of a random 192-bit key leaks nothing useful through timing.
	err := q.QueryRow(ctx, `SELECT id, name, last_used_at IS NULL OR last_used_at < now() - interval '1 minute'
		FROM api_keys WHERE key_hash = $1 AND NOT revoked`, hash(key)).Scan(&id, &name, &stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err == nil && stale {
		_, err = q.Exec(ctx, "UPDATE api_keys SET last_used_at = $2 WHERE id = $1", id, core.Now())
	}
	return &name, err
}

func requireKey(a *core.App, next http.Handler) http.Handler {
	if strings.EqualFold(core.Env("NIGHTJAR_REQUIRE_AUTH", "true"), "false") {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if needsKey(r.URL.Path) && !publicBadge(r.Context(), a.DB, r.URL.Path) {
			name, err := authenticate(r.Context(), a.DB, r.Header.Get("X-API-Key"))
			if err != nil {
				core.WriteError(w, 503, "cannot check the API key right now")
				return
			}
			if name == nil {
				core.WriteError(w, 401, "missing or invalid API key")
				return
			}
			info(r).keyName = name
		}
		next.ServeHTTP(w, r)
	})
}
