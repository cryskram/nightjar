// Package ctl is the command line client (nightjar ctl) and demo seed for the Nightjar API.
package ctl

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const defaultURL = "http://localhost:8000"

type client struct {
	base   string
	apiKey string
	http   *http.Client
}

func newClient(base, apiKey string) *client {
	return &client{base: strings.TrimRight(base, "/"), apiKey: apiKey, http: &http.Client{Timeout: 10 * time.Second}}
}

type response struct {
	status int
	body   []byte
	url    string
}

func (c *client) request(method, path string, params url.Values, body []byte, contentType string) (response, error) {
	u := c.base + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, u, rd)
	if err != nil {
		return response{}, err
	}
	if c.apiKey != "" {
		req.Header.Set("X-API-Key", c.apiKey)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return response{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return response{}, err
	}
	return response{status: resp.StatusCode, body: data, url: req.URL.String()}, nil
}

func (c *client) call(method, path string, params url.Values, body []byte, contentType string) (response, error) {
	res, err := c.request(method, path, params, body, contentType)
	if err != nil {
		return response{}, err
	}
	if res.status >= 400 {
		detail := ""
		var payload struct {
			Detail any `json:"detail"`
		}
		if err := json.Unmarshal(res.body, &payload); err == nil {
			if payload.Detail != nil {
				if s, ok := payload.Detail.(string); ok {
					detail = s
				} else {
					detail = fmt.Sprint(payload.Detail)
				}
			}
		} else {
			detail = strings.TrimSpace(string(res.body))
		}
		if detail != "" {
			return res, fmt.Errorf("HTTP %d: %s", res.status, detail)
		}
		return res, fmt.Errorf("HTTP %d", res.status)
	}
	return res, nil
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func printJSONBytes(w io.Writer, raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return err
	}
	return printJSON(w, v)
}

func normalizeJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeJSON(val)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = normalizeJSON(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = normalizeJSON(val)
		}
		return out
	default:
		return v
	}
}

func table(headers []string, rows [][]string) string {
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = utf8.RuneCountInString(h)
	}
	for _, row := range rows {
		for i, cell := range row {
			if n := utf8.RuneCountInString(cell); n > widths[i] {
				widths[i] = n
			}
		}
	}
	line := func(cells []string) string {
		parts := make([]string, len(cells))
		for i, cell := range cells {
			parts[i] = cell + strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell))
		}
		return strings.TrimRight(strings.Join(parts, "  "), " \t\r\n")
	}
	lines := []string{line(headers)}
	for _, row := range rows {
		lines = append(lines, line(row))
	}
	return strings.Join(lines, "\n")
}

type mainArgs struct {
	command     string
	positionals []string
	url         string
	urlSet      bool
	apiKey      string
	apiKeySet   bool
	json        bool
	open        bool
	dryRun      bool
	prune       bool
	format      string
	formatSet   bool
	interval    int
	intervalSet bool
	keyword     string
	keywordSet  bool
	help        bool
	used        map[string]bool
}

var commandFlags = map[string]map[string]bool{
	"ls":        {},
	"add":       {"interval": true, "keyword": true},
	"rm":        {},
	"pause":     {},
	"resume":    {},
	"incidents": {"open": true},
	"status":    {},
	"export":    {"format": true},
	"import":    {"dry-run": true, "prune": true},
}

func splitFlag(a string) (name, value string, hasValue bool) {
	if i := strings.IndexByte(a, '='); i >= 0 {
		return a[:i], a[i+1:], true
	}
	return a, "", false
}

func parseMain(args []string) (*mainArgs, error) {
	o := &mainArgs{used: map[string]bool{}, format: "yaml"}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.positionals = append(o.positionals, args[i+1:]...)
			break
		}
		if a == "-h" || a == "--help" {
			o.help = true
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, value, hasValue := splitFlag(a)
			switch name {
			case "--url", "--api-key", "--interval", "--keyword", "--format":
				if !hasValue {
					if i+1 >= len(args) {
						return nil, fmt.Errorf("argument %s: expected one argument", name)
					}
					i++
					value = args[i]
				}
				flag := strings.TrimPrefix(name, "--")
				o.used[flag] = true
				switch name {
				case "--url":
					o.url, o.urlSet = value, true
				case "--api-key":
					o.apiKey, o.apiKeySet = value, true
				case "--keyword":
					o.keyword, o.keywordSet = value, true
				case "--format":
					o.format, o.formatSet = value, true
				case "--interval":
					n, err := strconv.Atoi(value)
					if err != nil {
						return nil, fmt.Errorf("argument --interval: invalid int value: %q", value)
					}
					o.interval, o.intervalSet = n, true
				}
			case "--json", "--open", "--dry-run", "--prune":
				if hasValue {
					return nil, fmt.Errorf("argument %s: ignored explicit argument %q", name, value)
				}
				flag := strings.TrimPrefix(name, "--")
				o.used[flag] = true
				switch name {
				case "--json":
					o.json = true
				case "--open":
					o.open = true
				case "--dry-run":
					o.dryRun = true
				case "--prune":
					o.prune = true
				}
			default:
				return nil, fmt.Errorf("unrecognized arguments: %s", a)
			}
			continue
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			if len(a) > 1 && a[1] >= '0' && a[1] <= '9' {
				o.positionals = append(o.positionals, a)
				continue
			}
			return nil, fmt.Errorf("unrecognized arguments: %s", a)
		}
		o.positionals = append(o.positionals, a)
	}
	if len(o.positionals) == 0 {
		if o.help {
			return o, nil
		}
		return nil, errors.New("the following arguments are required: command")
	}
	o.command = o.positionals[0]
	rest := o.positionals[1:]
	allowed, ok := commandFlags[o.command]
	if !ok {
		return nil, fmt.Errorf("argument command: invalid choice: %q", o.command)
	}
	if o.help {
		return o, nil
	}
	for flag := range o.used {
		if flag == "url" || flag == "api-key" || flag == "json" {
			continue
		}
		if !allowed[flag] {
			return nil, fmt.Errorf("unrecognized arguments: --%s", flag)
		}
	}
	switch o.command {
	case "add":
		if len(rest) < 3 {
			return nil, errors.New("the following arguments are required: name, type, target")
		}
		if len(rest) > 3 {
			return nil, fmt.Errorf("unrecognized arguments: %s", strings.Join(rest[3:], " "))
		}
	case "rm", "pause", "resume":
		if len(rest) < 1 {
			return nil, errors.New("the following arguments are required: id")
		}
		if len(rest) > 1 {
			return nil, fmt.Errorf("unrecognized arguments: %s", strings.Join(rest[1:], " "))
		}
		if _, err := strconv.Atoi(rest[0]); err != nil {
			return nil, fmt.Errorf("argument id: invalid int value: %q", rest[0])
		}
	case "import":
		if len(rest) < 1 {
			return nil, errors.New("the following arguments are required: file")
		}
		if len(rest) > 1 {
			return nil, fmt.Errorf("unrecognized arguments: %s", strings.Join(rest[1:], " "))
		}
	case "ls", "incidents", "status", "export":
		if len(rest) > 0 {
			return nil, fmt.Errorf("unrecognized arguments: %s", strings.Join(rest, " "))
		}
	}
	if o.formatSet && o.format != "yaml" && o.format != "json" {
		return nil, fmt.Errorf("argument --format: invalid choice: %q (choose from 'yaml', 'json')", o.format)
	}
	o.positionals = rest
	return o, nil
}

func (o *mainArgs) resolvedURL() string {
	if o.urlSet {
		return o.url
	}
	if v, ok := os.LookupEnv("NIGHTJAR_URL"); ok {
		return v
	}
	return defaultURL
}

func (o *mainArgs) resolvedKey() string {
	if o.apiKeySet {
		return o.apiKey
	}
	return os.Getenv("NIGHTJAR_API_KEY")
}

type monitorOut struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Target   string `json:"target"`
	Status   string `json:"status"`
	Enabled  bool   `json:"enabled"`
	Interval int    `json:"interval_s"`
}

func (c *client) uptime24h(id int) string {
	res, err := c.request("GET", fmt.Sprintf("/api/monitors/%d/stats", id), nil, nil, "")
	if err != nil || res.status != 200 {
		return "-"
	}
	var stats struct {
		UptimePct *float64 `json:"uptime_pct"`
	}
	if err := json.Unmarshal(res.body, &stats); err != nil || stats.UptimePct == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f%%", *stats.UptimePct)
}

func runCommand(o *mainArgs, c *client, stdout io.Writer) error {
	switch o.command {
	case "ls":
		res, err := c.call("GET", "/api/monitors", nil, nil, "")
		if err != nil {
			return err
		}
		if o.json {
			return printJSONBytes(stdout, res.body)
		}
		var monitors []monitorOut
		if err := json.Unmarshal(res.body, &monitors); err != nil {
			return err
		}
		rows := make([][]string, 0, len(monitors))
		for _, m := range monitors {
			rows = append(rows, []string{strconv.Itoa(m.ID), m.Status, m.Name, m.Type, m.Target, c.uptime24h(m.ID)})
		}
		_, err = fmt.Fprintln(stdout, table([]string{"ID", "STATUS", "NAME", "TYPE", "TARGET", "UPTIME 24H"}, rows))
		return err
	case "add":
		var payload struct {
			Name      string         `json:"name"`
			Type      string         `json:"type"`
			Target    string         `json:"target"`
			IntervalS *int           `json:"interval_s,omitempty"`
			Config    map[string]any `json:"config,omitempty"`
		}
		payload.Name, payload.Type, payload.Target = o.positionals[0], o.positionals[1], o.positionals[2]
		if o.intervalSet {
			n := o.interval
			payload.IntervalS = &n
		}
		if o.keywordSet {
			payload.Config = map[string]any{"keyword": o.keyword}
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		res, err := c.call("POST", "/api/monitors", nil, raw, "application/json")
		if err != nil {
			return err
		}
		if o.json {
			return printJSONBytes(stdout, res.body)
		}
		var m monitorOut
		if err := json.Unmarshal(res.body, &m); err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "created monitor %d: %s\n", m.ID, m.Name)
		return err
	case "rm":
		n, _ := strconv.Atoi(o.positionals[0])
		id := strconv.Itoa(n)
		if _, err := c.call("DELETE", "/api/monitors/"+id, nil, nil, ""); err != nil {
			return err
		}
		if o.json {
			return printJSON(stdout, map[string]int{"deleted": n})
		}
		_, err := fmt.Fprintf(stdout, "removed monitor %d\n", n)
		return err
	case "pause", "resume":
		n, _ := strconv.Atoi(o.positionals[0])
		id := strconv.Itoa(n)
		res, err := c.call("POST", "/api/monitors/"+id+"/"+o.command, nil, nil, "")
		if err != nil {
			return err
		}
		if o.json {
			return printJSONBytes(stdout, res.body)
		}
		var m monitorOut
		if err := json.Unmarshal(res.body, &m); err != nil {
			return err
		}
		state := "paused"
		if m.Enabled {
			state = "enabled"
		}
		_, err = fmt.Fprintf(stdout, "monitor %d (%s): %s\n", m.ID, m.Name, state)
		return err
	case "incidents":
		params := url.Values{}
		if o.open {
			params.Set("open", "true")
		}
		res, err := c.call("GET", "/api/incidents", params, nil, "")
		if err != nil {
			return err
		}
		if o.json {
			return printJSONBytes(stdout, res.body)
		}
		var incidents []struct {
			ID           int     `json:"id"`
			MonitorName  string  `json:"monitor_name"`
			StartedAt    string  `json:"started_at"`
			DurationS    float64 `json:"duration_s"`
			Acknowledged bool    `json:"acknowledged"`
			Cause        *string `json:"cause"`
		}
		if err := json.Unmarshal(res.body, &incidents); err != nil {
			return err
		}
		rows := make([][]string, 0, len(incidents))
		for _, i := range incidents {
			started := i.StartedAt
			if len(started) > 19 {
				started = started[:19]
			}
			started = strings.Replace(started, "T", " ", 1)
			ack := "-"
			if i.Acknowledged {
				ack = "yes"
			}
			cause := ""
			if i.Cause != nil {
				cause = *i.Cause
			}
			rows = append(rows, []string{
				strconv.Itoa(i.ID), i.MonitorName, started,
				fmt.Sprintf("%.0fs", i.DurationS), ack, cause,
			})
		}
		_, err = fmt.Fprintln(stdout, table([]string{"ID", "MONITOR", "STARTED", "DURATION", "ACK", "CAUSE"}, rows))
		return err
	case "status":
		// The public status feed leaves out private monitors, so the owner's view uses the summary.
		res, err := c.call("GET", "/api/stats/summary", nil, nil, "")
		if err != nil {
			return err
		}
		var sum struct {
			Overall       string   `json:"overall"`
			Monitors      int      `json:"monitors"`
			Up            int      `json:"up"`
			Down          int      `json:"down"`
			Unknown       int      `json:"unknown"`
			OpenIncidents int      `json:"open_incidents"`
			UptimePct24h  *float64 `json:"uptime_pct_24h"`
		}
		if err := json.Unmarshal(res.body, &sum); err != nil {
			return err
		}
		switch {
		case sum.Down > 0 && sum.Down*2 >= sum.Monitors:
			sum.Overall = "major_outage"
		case sum.Down > 0:
			sum.Overall = "degraded"
		case sum.Unknown > 0 || sum.Monitors == 0:
			sum.Overall = "unknown"
		default:
			sum.Overall = "operational"
		}
		if o.json {
			return printJSON(stdout, sum)
		}
		_, err = fmt.Fprintf(stdout, "overall: %s\nmonitors: %d (%d up, %d down, %d unknown)\nopen incidents: %d\n",
			sum.Overall, sum.Monitors, sum.Up, sum.Down, sum.Unknown, sum.OpenIncidents)
		return err
	case "export":
		res, err := c.call("GET", "/api/config/export", nil, nil, "")
		if err != nil {
			return err
		}
		if o.json || o.format == "json" {
			var data any
			if err := yaml.Unmarshal(res.body, &data); err != nil {
				return err
			}
			return printJSON(stdout, normalizeJSON(data))
		}
		if _, err := stdout.Write(res.body); err != nil {
			return err
		}
		if !bytes.HasSuffix(res.body, []byte("\n")) {
			_, err = fmt.Fprintln(stdout)
			return err
		}
		return nil
	case "import":
		file := o.positionals[0]
		read := func() ([]byte, error) { return os.ReadFile(file) }
		if file == "-" {
			read = func() ([]byte, error) { return io.ReadAll(os.Stdin) }
		}
		content, err := read()
		if err != nil {
			return fmt.Errorf("cannot read %s: %v", file, err)
		}
		params := url.Values{}
		if o.dryRun {
			params.Set("dry_run", "true")
		}
		if o.prune {
			params.Set("prune", "true")
		}
		res, err := c.call("POST", "/api/config/import", params, content, "")
		if err != nil {
			return err
		}
		if o.json {
			return printJSONBytes(stdout, res.body)
		}
		var summary struct {
			Monitors importSection `json:"monitors"`
			Channels importSection `json:"channels"`
		}
		if err := json.Unmarshal(res.body, &summary); err != nil {
			return err
		}
		if o.dryRun {
			if _, err := fmt.Fprintln(stdout, "dry run: no changes applied"); err != nil {
				return err
			}
		}
		rows := [][]string{
			{"monitors", strconv.Itoa(len(summary.Monitors.Created)), strconv.Itoa(len(summary.Monitors.Updated)),
				strconv.Itoa(len(summary.Monitors.Deleted)), strconv.Itoa(len(summary.Monitors.Unchanged))},
			{"channels", strconv.Itoa(len(summary.Channels.Created)), strconv.Itoa(len(summary.Channels.Updated)),
				strconv.Itoa(len(summary.Channels.Deleted)), strconv.Itoa(len(summary.Channels.Unchanged))},
		}
		_, err = fmt.Fprintln(stdout, table([]string{"SECTION", "CREATED", "UPDATED", "DELETED", "UNCHANGED"}, rows))
		return err
	}
	return fmt.Errorf("unknown command: %s", o.command)
}

type importSection struct {
	Created   []string `json:"created"`
	Updated   []string `json:"updated"`
	Deleted   []string `json:"deleted"`
	Unchanged []string `json:"unchanged"`
}

func helpText(command string) string {
	if command != "" {
		switch command {
		case "add":
			return "usage: nightjar ctl add NAME TYPE TARGET [--interval N] [--keyword K]\n"
		case "rm", "pause", "resume":
			return fmt.Sprintf("usage: nightjar ctl %s ID\n", command)
		case "incidents":
			return "usage: nightjar ctl incidents [--open]\n"
		case "export":
			return "usage: nightjar ctl export [--format {yaml,json}]\n"
		case "import":
			return "usage: nightjar ctl import FILE [--dry-run] [--prune]\n\nUse - as FILE to read standard input.\n"
		default:
			return fmt.Sprintf("usage: nightjar ctl %s\n", command)
		}
	}
	return `usage: nightjar ctl [--url URL] [--api-key KEY] [--json] COMMAND ...

Command line client for the Nightjar API.

commands:
  ls        list monitors
  add       create a monitor
  rm        delete a monitor
  pause     disable a monitor
  resume    enable a monitor
  incidents list incidents
  status    overall status
  export    export monitors and channels
  import    import monitors and channels from a YAML file
`
}

// Main runs nightjar ctl and returns its exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	o, err := parseMain(args)
	if err != nil {
		fmt.Fprintln(stderr, "usage: nightjar ctl [--url URL] [--api-key KEY] [--json] COMMAND ...")
		fmt.Fprintf(stderr, "nightjar ctl: error: %v\n", err)
		return 2
	}
	if o.help {
		fmt.Fprint(stdout, helpText(o.command))
		return 0
	}
	c := newClient(o.resolvedURL(), o.resolvedKey())
	if err := runCommand(o, c, stdout); err != nil {
		fmt.Fprintf(stderr, "nightjar ctl: %v\n", err)
		return 1
	}
	return 0
}
