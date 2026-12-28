// Package tags groups monitors with tags and serves tag listings.
package tags

import (
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/cryskram/nightjar/internal/core"
)

var tagRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,49}$`)

type TagSummary struct {
	Tag   string `db:"tag" json:"tag"`
	Count int    `db:"count" json:"count"`
	Up    int    `db:"up" json:"up"`
	Down  int    `db:"down" json:"down"`
}

type TagMonitor struct {
	ID     int    `db:"id" json:"id"`
	Name   string `db:"name" json:"name"`
	Type   string `db:"type" json:"type"`
	Target string `db:"target" json:"target"`
	Status string `db:"status" json:"status"`
}

type TagsOut struct {
	Tags []string `json:"tags"`
}

type tagRow struct {
	Tag string `db:"tag"`
}

type tagsPayload struct {
	Tags []string `json:"tags"`
}

func Register(a *core.App) {
	a.Handle("GET /api/tags", listTags(a))
	a.Handle("GET /api/tags/{tag}/monitors", monitorsForTag(a))
	a.Handle("GET /api/monitors/{id}/tags", getMonitorTags(a))
	a.Handle("PUT /api/monitors/{id}/tags", replaceMonitorTags(a))
}

func normalize(raw []string) ([]string, error) {
	seen := map[string]bool{}
	tags := make([]string, 0, len(raw))
	for _, tag := range raw {
		value := strings.ToLower(strings.TrimSpace(tag))
		if !tagRe.MatchString(value) {
			return nil, core.Err(422, "tag must match ^[a-z0-9][a-z0-9_-]{0,49}$")
		}
		if !seen[value] {
			seen[value] = true
			tags = append(tags, value)
		}
	}
	sort.Strings(tags)
	return tags, nil
}

func listTags(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		rows, err := core.All[TagSummary](r.Context(), a.DB, `SELECT mt.tag,
			COUNT(mt.monitor_id)::int AS count,
			COALESCE(SUM(CASE WHEN m.status = 'up' THEN 1 ELSE 0 END), 0)::int AS up,
			COALESCE(SUM(CASE WHEN m.status = 'down' THEN 1 ELSE 0 END), 0)::int AS down
			FROM monitor_tags mt JOIN monitors m ON m.id = mt.monitor_id
			GROUP BY mt.tag ORDER BY mt.tag`)
		if err != nil {
			return err
		}
		if rows == nil {
			rows = []TagSummary{}
		}
		return core.JSON(w, 200, rows)
	}
}

func monitorsForTag(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		tag := strings.ToLower(strings.TrimSpace(r.PathValue("tag")))
		rows, err := core.All[TagMonitor](r.Context(), a.DB, `SELECT m.id, m.name, m.type, m.target, m.status
			FROM monitors m JOIN monitor_tags mt ON mt.monitor_id = m.id
			WHERE mt.tag = $1 ORDER BY m.id`, tag)
		if err != nil {
			return err
		}
		if rows == nil {
			rows = []TagMonitor{}
		}
		return core.JSON(w, 200, rows)
	}
}

func getMonitorTags(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		if _, err := core.GetMonitor(r.Context(), a.DB, id); err != nil {
			return err
		}
		rows, err := core.All[tagRow](r.Context(), a.DB,
			"SELECT tag FROM monitor_tags WHERE monitor_id = $1 ORDER BY tag", id)
		if err != nil {
			return err
		}
		tags := make([]string, 0, len(rows))
		for _, row := range rows {
			tags = append(tags, row.Tag)
		}
		return core.JSON(w, 200, TagsOut{Tags: tags})
	}
}

func replaceMonitorTags(a *core.App) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := core.PathID(r)
		if err != nil {
			return err
		}
		var payload tagsPayload
		if err := core.Decode(w, r, &payload); err != nil {
			return err
		}
		if payload.Tags == nil {
			return core.Err(422, "tags must be a list")
		}
		tags, err := normalize(payload.Tags)
		if err != nil {
			return err
		}
		if _, err := core.GetMonitor(r.Context(), a.DB, id); err != nil {
			return err
		}
		err = core.Tx(r.Context(), a.DB, func(q core.Q) error {
			if _, err := q.Exec(r.Context(), "DELETE FROM monitor_tags WHERE monitor_id = $1", id); err != nil {
				return err
			}
			for _, tag := range tags {
				if _, err := q.Exec(r.Context(), "INSERT INTO monitor_tags (monitor_id, tag) VALUES ($1, $2)", id, tag); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		return core.JSON(w, 200, TagsOut{Tags: tags})
	}
}
