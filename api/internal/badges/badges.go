package badges

import (
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cryskram/nightjar/internal/core"
)

var utcnow = core.Now

var windows = map[string]time.Duration{
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
	"30d": 30 * 24 * time.Hour,
}

const font = "Verdana,Geneva,DejaVu Sans,sans-serif"

var colors = map[string]string{
	"green":  "#4c1",
	"yellow": "#dfb317",
	"red":    "#e05d44",
	"grey":   "#9f9f9f",
}

var xmlReplacer = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
	"'", "&#39;",
)

func Register(a *core.App) {
	a.Handle("GET /api/monitors/{id}/badge.svg", uptimeBadge(a))
	a.Handle("GET /api/monitors/{id}/status.svg", statusBadge(a))
}

func svg(label, value, fill string) string {
	label, value = xmlReplacer.Replace(label), xmlReplacer.Replace(value)
	lw, vw := 7*utf8.RuneCountInString(label)+20, 7*utf8.RuneCountInString(value)+20
	total := lw + vw
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" role="img">`+
		`<rect width="%d" height="20" fill="#555"/>`+
		`<rect x="%d" width="%d" height="20" fill="%s"/>`+
		`<text x="%d" y="14" text-anchor="middle" font-family="%s" font-size="11" fill="#fff">%s</text>`+
		`<text x="%d" y="14" text-anchor="middle" font-family="%s" font-size="11" fill="#fff">%s</text>`+
		`</svg>`, total, lw, lw, vw, fill, lw/2, font, label, lw+vw/2, font, value)
}

func writeBadge(w http.ResponseWriter, label, value, fill string) error {
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "max-age=60")
	_, err := w.Write([]byte(svg(label, value, fill)))
	return err
}

func uptimeColor(pct float64) string {
	if pct >= 99 {
		return colors["green"]
	}
	if pct >= 95 {
		return colors["yellow"]
	}
	return colors["red"]
}

func uptimeBadge(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		window := "24h"
		if r.URL.Query().Has("window") {
			window = r.URL.Query().Get("window")
		}
		d, ok := windows[window]
		if !ok {
			return core.Err(422, "window must be 24h, 7d or 30d")
		}
		label := r.URL.Query().Get("label")
		if label == "" && !r.URL.Query().Has("label") {
			label = "uptime"
		}
		ctx := r.Context()
		if _, err := core.GetMonitor(ctx, a.DB, id); err != nil {
			return err
		}
		since := utcnow().Add(-d)
		var checks, up int
		if err := a.DB.QueryRow(ctx, `SELECT count(*),
			(count(*) FILTER (WHERE ok))
			FROM check_results WHERE monitor_id = $1 AND ts >= $2`, id, since).
			Scan(&checks, &up); err != nil {
			return err
		}
		pct := core.Pct(up, checks)
		if pct == nil {
			return writeBadge(w, label, "n/a", colors["grey"])
		}
		return writeBadge(w, label, fmt.Sprintf("%.2f%%", *pct), uptimeColor(*pct))
	}
}

func statusBadge(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		label := r.URL.Query().Get("label")
		if label == "" && !r.URL.Query().Has("label") {
			label = "status"
		}
		m, err := core.GetMonitor(r.Context(), a.DB, id)
		if err != nil {
			return err
		}
		status, fill := m.Current(utcnow()), colors["grey"]
		if c, ok := map[string]string{"up": colors["green"], "down": colors["red"]}[status]; ok {
			fill = c
		}
		return writeBadge(w, label, status, fill)
	}
}
