// Package traffic copies daily visits per site from Cloudflare Web Analytics.
//
// Set CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN (Account Analytics: Read), then put the site's
// Web Analytics tag in its monitor config as analytics_site_tag.
package traffic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

var apiURL = "https://api.cloudflare.com/client/v4/graphql"

var utcnow = core.Now

const (
	historyDays = 90
	chunkDays   = 7 // Cloudflare keeps unsampled events for 7 days
)

// SiteTag returns the monitor's analytics_site_tag, or "" when it is absent or not 32 lower-case hex digits.
func SiteTag(m *core.Monitor) string {
	if m == nil || m.Config == nil {
		return ""
	}
	tag, ok := m.Config["analytics_site_tag"].(string)
	if !ok || len(tag) != 32 {
		return ""
	}
	for _, c := range tag {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return ""
		}
	}
	return tag
}

func Register(a *core.App) {
	a.Job("traffic", time.Hour, func(ctx context.Context, q core.Q) error {
		return syncJob(ctx, q)
	})
}

func quoted(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// The GraphQL schema's scalar types for these filter fields are not certain
// enough to declare as variables, so values are JSON-quoted inline.
func query(account, tag string, start, end time.Time) string {
	where := fmt.Sprintf("siteTag: %s, date_geq: %s, date_leq: %s", quoted(tag), quoted(start.Format("2006-01-02")), quoted(end.Format("2006-01-02")))
	return fmt.Sprintf("{ viewer { accounts(filter: {accountTag: %s}) { rumPageloadEventsAdaptiveGroups(limit: 100, filter: {%s}) { count sum { visits } dimensions { date } } } } }", quoted(account), where)
}

type dayCounts struct {
	visits int
	views  int
}

// fetch returns {day: (visits, views)} for the days Cloudflare has data for.
func fetch(ctx context.Context, client *http.Client, account, token, tag string, start, end time.Time) (map[string]dayCounts, error) {
	if client == nil {
		client = http.DefaultClient
	}
	body, err := json.Marshal(map[string]string{"query": query(account, tag, start, end)})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("cloudflare api returned status %d", resp.StatusCode)
	}
	var decoded struct {
		Data *struct {
			Viewer *struct {
				Accounts []struct {
					Groups []struct {
						Count int `json:"count"`
						Sum   struct {
							Visits int `json:"visits"`
						} `json:"sum"`
						Dimensions struct {
							Date string `json:"date"`
						} `json:"dimensions"`
					} `json:"rumPageloadEventsAdaptiveGroups"`
				} `json:"accounts"`
			} `json:"viewer"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&decoded); err != nil {
		return nil, errors.New("invalid cloudflare response")
	}
	if len(decoded.Errors) > 0 {
		msg := decoded.Errors[0].Message
		if msg == "" {
			msg = "unknown GraphQL error"
		}
		return nil, errors.New(msg)
	}
	if decoded.Data == nil || decoded.Data.Viewer == nil || len(decoded.Data.Viewer.Accounts) == 0 {
		return nil, errors.New("invalid cloudflare response")
	}
	found := map[string]dayCounts{}
	for _, g := range decoded.Data.Viewer.Accounts[0].Groups {
		day, err := time.Parse("2006-01-02", g.Dimensions.Date)
		if err != nil {
			return nil, errors.New("invalid cloudflare response")
		}
		found[day.Format("2006-01-02")] = dayCounts{g.Sum.Visits, g.Count}
	}
	return found, nil
}

func dateOnly(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// sync refreshes the last week, or the whole history the first time.
func sync(ctx context.Context, q core.Q, client *http.Client, account, token string, m *core.Monitor, today time.Time) error {
	today = dateOnly(today)
	tag := SiteTag(m)
	var known *string
	if err := q.QueryRow(ctx, "SELECT min(day)::text FROM daily_visits WHERE monitor_id = $1", m.ID).Scan(&known); err != nil {
		return err
	}
	days := chunkDays
	if known == nil {
		days = historyDays
	}
	oldestWanted := today.AddDate(0, 0, -(days - 1))
	found := map[string]dayCounts{}
	end, coveredFrom := today, today
	for !end.Before(oldestWanted) {
		coveredFrom = end.AddDate(0, 0, -(chunkDays - 1))
		if coveredFrom.Before(oldestWanted) {
			coveredFrom = oldestWanted
		}
		groups, err := fetch(ctx, client, account, token, tag, coveredFrom, end)
		if err != nil {
			return err
		}
		for d, c := range groups {
			found[d] = c
		}
		end = coveredFrom.AddDate(0, 0, -1)
	}

	first := ""
	if known != nil {
		first = *known
	}
	for d := range found {
		if first == "" || d < first {
			first = d
		}
	}
	if first == "" {
		return nil
	}
	// Cloudflare omits quiet days. After counting began, a missing day really is zero.
	day := first
	if coveredFrom.Format("2006-01-02") > day {
		day = coveredFrom.Format("2006-01-02")
	}
	for {
		counts := found[day]
		if _, err := q.Exec(ctx, `INSERT INTO daily_visits (monitor_id, day, visits, views)
			VALUES ($1, $2::date, $3, $4)
			ON CONFLICT (monitor_id, day) DO UPDATE SET visits = EXCLUDED.visits, views = EXCLUDED.views`,
			m.ID, day, counts.visits, counts.views); err != nil {
			return err
		}
		if day >= today.Format("2006-01-02") {
			break
		}
		t, err := time.Parse("2006-01-02", day)
		if err != nil {
			return err
		}
		day = t.AddDate(0, 0, 1).Format("2006-01-02")
	}
	return nil
}

func syncJob(ctx context.Context, q core.Q) error {
	account, token := os.Getenv("CLOUDFLARE_ACCOUNT_ID"), os.Getenv("CLOUDFLARE_API_TOKEN")
	if account == "" || token == "" {
		return nil
	}
	client := &http.Client{Timeout: 10 * time.Second}
	monitors, err := core.All[core.Monitor](ctx, q, "SELECT "+core.MonitorCols+" FROM monitors WHERE enabled ORDER BY id")
	if err != nil {
		return err
	}
	today := utcnow()
	for i := range monitors {
		m := &monitors[i]
		if SiteTag(m) == "" {
			continue
		}
		err := core.Tx(ctx, q, func(q core.Q) error {
			return sync(ctx, q, client, account, token, m, today)
		})
		if err != nil {
			slog.Warn("visits not updated", "monitor", m.Name, "err", err)
			return nil // the worker also runs the checks, so never wait on a failing API twice
		}
	}
	return nil
}
