package ctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

type seedMonitor struct {
	Name      string         `json:"name"`
	Type      string         `json:"type"`
	Target    string         `json:"target"`
	IntervalS int            `json:"interval_s,omitempty"`
	Config    map[string]any `json:"config,omitempty"`
}

type seedChannel struct {
	Name   string         `json:"name"`
	Type   string         `json:"type"`
	Config map[string]any `json:"config"`
}

var seedMonitors = []seedMonitor{
	{Name: "Nightjar API", Type: "http", Target: "http://api:8000/api/healthz", IntervalS: 30},
	{Name: "Example.com", Type: "http", Target: "https://example.com", Config: map[string]any{"keyword": "Example Domain"}},
	{Name: "Broken endpoint", Type: "http", Target: "http://api:8000/api/does-not-exist", IntervalS: 30,
		Config: map[string]any{"expected_status": []int{200}}},
	{Name: "Postgres", Type: "tcp", Target: "db:5432"},
	{Name: "Example DNS", Type: "dns", Target: "example.com"},
	{Name: "Example TLS", Type: "ssl", Target: "example.com"},
	{Name: "Nightly backup", Type: "push", Target: "", IntervalS: 86400},
}

var seedChannelSpec = seedChannel{
	Name: "Ops email", Type: "email", Config: map[string]any{"to": "ops@example.com"},
}

type seedNetError struct{ err error }

func (e *seedNetError) Error() string { return e.err.Error() }

type seedHTTPError struct {
	status int
	method string
	url    string
}

func (e *seedHTTPError) Error() string {
	return fmt.Sprintf("Nightjar API returned %d for %s %s", e.status, e.method, e.url)
}

func pyList(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	parts := make([]string, len(items))
	for i, item := range items {
		item = strings.ReplaceAll(item, `\`, `\\`)
		item = strings.ReplaceAll(item, `'`, `\'`)
		parts[i] = "'" + item + "'"
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func runSeed(c *client, stdout io.Writer) error {
	res, err := c.request("GET", "/api/monitors", nil, nil, "")
	if err != nil {
		return &seedNetError{err}
	}
	if res.status >= 400 {
		return &seedHTTPError{res.status, "GET", res.url}
	}
	var existingMonitors []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(res.body, &existingMonitors); err != nil {
		return err
	}
	names := map[string]bool{}
	for _, m := range existingMonitors {
		names[m.Name] = true
	}
	created := []string{}
	skipped := []string{}
	for _, spec := range seedMonitors {
		if names[spec.Name] {
			skipped = append(skipped, spec.Name)
			continue
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return err
		}
		res, err := c.request("POST", "/api/monitors", nil, raw, "application/json")
		if err != nil {
			return &seedNetError{err}
		}
		if res.status >= 400 {
			return &seedHTTPError{res.status, "POST", res.url}
		}
		created = append(created, spec.Name)
	}

	channelState := "created"
	channelError := ""
	res, err = c.request("GET", "/api/channels", nil, nil, "")
	if err != nil {
		return &seedNetError{err}
	}
	if res.status == 404 {
		channelState = "failed"
		channelError = "GET /api/channels -> 404 (endpoint absent)"
	} else if res.status >= 400 {
		return &seedHTTPError{res.status, "GET", res.url}
	} else {
		var channels []struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(res.body, &channels); err != nil {
			return err
		}
		present := false
		for _, ch := range channels {
			if ch.Name == seedChannelSpec.Name {
				present = true
			}
		}
		if present {
			channelState = "skipped"
		} else {
			raw, err := json.Marshal(seedChannelSpec)
			if err != nil {
				return err
			}
			res, err := c.request("POST", "/api/channels", nil, raw, "application/json")
			if err != nil {
				return &seedNetError{err}
			}
			if res.status == 404 || res.status == 422 {
				channelState = "failed"
				channelError = fmt.Sprintf("POST /api/channels -> %d", res.status)
			} else if res.status >= 400 {
				return &seedHTTPError{res.status, "POST", res.url}
			}
		}
	}

	if _, err := fmt.Fprintf(stdout, "monitors created: %d %s\n", len(created), pyList(created)); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(stdout, "monitors skipped (already present): %d %s\n", len(skipped), pyList(skipped)); err != nil {
		return err
	}
	line := fmt.Sprintf("channel %s: %s", seedChannelSpec.Name, channelState)
	if channelError != "" {
		line += fmt.Sprintf(" (%s)", channelError)
	}
	_, err = fmt.Fprintln(stdout, line)
	return err
}

func parseSeedArgs(args []string) (string, bool, bool, error) {
	rawURL := ""
	urlSet := false
	help := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-h" || a == "--help" {
			help = true
			continue
		}
		if strings.HasPrefix(a, "--url=") {
			rawURL = strings.TrimPrefix(a, "--url=")
			urlSet = true
			continue
		}
		if a == "--url" {
			if i+1 >= len(args) {
				return "", false, false, errors.New("argument --url: expected one argument")
			}
			i++
			rawURL = args[i]
			urlSet = true
			continue
		}
		return "", false, false, fmt.Errorf("unrecognized arguments: %s", a)
	}
	if !urlSet {
		if v, ok := os.LookupEnv("NIGHTJAR_URL"); ok {
			rawURL = v
		} else {
			rawURL = defaultURL
		}
	}
	return rawURL, urlSet, help, nil
}

// Seed creates the demo monitors and channel, skipping names that already exist, and returns an exit code.
func Seed(args []string, stdout, stderr io.Writer) int {
	rawURL, _, help, err := parseSeedArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, "usage: nightjar seed [--url URL]")
		fmt.Fprintf(stderr, "nightjar seed: error: %v\n", err)
		return 2
	}
	if help {
		fmt.Fprintln(stdout, "usage: nightjar seed [--url URL]\n\nSeed Nightjar with demo monitors.")
		return 0
	}
	c := newClient(rawURL, os.Getenv("NIGHTJAR_API_KEY"))
	if err := runSeed(c, stdout); err != nil {
		var netErr *seedNetError
		if errors.As(err, &netErr) {
			fmt.Fprintf(stderr, "Nightjar API unreachable at %s: %v\n", rawURL, netErr.err)
			return 1
		}
		var httpErr *seedHTTPError
		if errors.As(err, &httpErr) {
			fmt.Fprintln(stderr, httpErr.Error())
			return 1
		}
		fmt.Fprintf(stderr, "nightjar seed: %v\n", err)
		return 1
	}
	return 0
}
