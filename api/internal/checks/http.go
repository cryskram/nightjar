package checks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

// One shared client; keep-alives off so every check measures a fresh connection.
var httpClient = &http.Client{
	Transport: &http.Transport{DisableKeepAlives: true, Proxy: http.ProxyFromEnvironment},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 20 {
			return errors.New("too many redirects")
		}
		return nil
	},
}

func checkHTTP(ctx context.Context, m *core.Monitor) core.Outcome {
	start := time.Now()
	ctx, cancel := withTimeout(ctx, m)
	defer cancel()
	fail := func(code *int, err string) core.Outcome {
		return core.Outcome{OK: false, LatencyMS: latencyMS(start), StatusCode: code, Error: err}
	}

	method := configString(m.Config, "method", "GET")
	req, err := http.NewRequestWithContext(ctx, method, m.Target, nil)
	if err != nil {
		return fail(nil, "connection error: "+err.Error())
	}
	req.Header.Set("User-Agent", "Nightjar/1.0")
	if headers, ok := m.Config["headers"].(map[string]any); ok {
		keys := make([]string, 0, len(headers))
		for k := range headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if strings.EqualFold(k, "host") {
				req.Host = fmt.Sprint(headers[k])
				continue
			}
			req.Header.Set(k, fmt.Sprint(headers[k]))
		}
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		if isTimeout(ctx, err) {
			return fail(nil, timeoutError(m))
		}
		var ue *url.Error
		if errors.As(err, &ue) && ue.Err != nil {
			err = ue.Err
		}
		return fail(nil, "connection error: "+err.Error())
	}
	defer resp.Body.Close()
	code := resp.StatusCode

	if v, present := m.Config["expected_status"]; present && v != nil {
		expected := expectedStatuses(v)
		if !expected.contains(code) {
			return fail(&code, fmt.Sprintf("expected status %s got %d", expected.format(), code))
		}
	} else if code < 200 || code > 399 {
		return fail(&code, fmt.Sprintf("expected status 200-399 got %d", code))
	}

	if v, present := m.Config["keyword"]; present && v != nil {
		keyword := fmt.Sprint(v)
		if s, ok := v.(string); ok {
			keyword = s
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if !strings.Contains(string(body), keyword) {
			return fail(&code, fmt.Sprintf("keyword '%s' not found", keyword))
		}
	}
	return core.Outcome{OK: true, LatencyMS: latencyMS(start), StatusCode: &code}
}

type statusList []int

func (s statusList) contains(code int) bool {
	for _, c := range s {
		if c == code {
			return true
		}
	}
	return false
}

func (s statusList) format() string {
	parts := make([]string, len(s))
	for i, c := range s {
		parts[i] = fmt.Sprint(c)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// expectedStatuses accepts the []any of float64 that JSON decoding produces.
func expectedStatuses(v any) statusList {
	var out statusList
	switch list := v.(type) {
	case []any:
		for _, item := range list {
			if f, ok := numValue(item); ok {
				out = append(out, int(f))
			}
		}
	case []int:
		out = append(out, list...)
	case []float64:
		for _, f := range list {
			out = append(out, int(f))
		}
	case []float32:
		for _, f := range list {
			out = append(out, int(f))
		}
	}
	return out
}
