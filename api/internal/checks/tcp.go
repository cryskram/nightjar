package checks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

// parseTCP accepts "host:port" or "[::1]:443" only.
func parseTCP(target string) (string, int, error) {
	target = strings.TrimSpace(target)
	var host, port string
	if strings.HasPrefix(target, "[") {
		rest := target[1:]
		end := strings.Index(rest, "]")
		if end < 0 || !strings.HasPrefix(rest[end+1:], ":") {
			return "", 0, fmt.Errorf("invalid target %q", target)
		}
		host, port = rest[:end], rest[end+2:]
	} else {
		i := strings.LastIndex(target, ":")
		if i < 0 {
			return "", 0, fmt.Errorf("invalid target %q", target)
		}
		host, port = target[:i], target[i+1:]
		if strings.Contains(host, ":") {
			return "", 0, fmt.Errorf("invalid target %q", target)
		}
	}
	host = strings.TrimSpace(host)
	port = strings.TrimSpace(port)
	n, err := strconv.Atoi(port)
	if host == "" || port == "" || err != nil || !allDigits(port) || n <= 0 || n >= 65536 {
		return "", 0, fmt.Errorf("invalid target %q", target)
	}
	return host, n, nil
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

func checkTCP(ctx context.Context, m *core.Monitor) core.Outcome {
	start := time.Now()
	fail := func(msg string) core.Outcome {
		return core.Outcome{OK: false, LatencyMS: latencyMS(start), Error: msg}
	}
	host, port, err := parseTCP(m.Target)
	if err != nil {
		return fail("invalid target")
	}
	ctx, cancel := withTimeout(ctx, m)
	defer cancel()
	d := net.Dialer{Timeout: m.Timeout()}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		var dnsErr *net.DNSError
		switch {
		case errors.Is(err, syscall.ECONNREFUSED):
			return fail("connection refused")
		case isTimeout(ctx, err):
			return fail(timeoutError(m))
		case errors.As(err, &dnsErr):
			msg := dnsErr.Err
			if msg == "" {
				msg = dnsErr.Error()
			}
			return fail("dns failure: " + msg)
		default:
			return fail("connection error: " + err.Error())
		}
	}
	conn.Close()
	return core.Outcome{OK: true, LatencyMS: latencyMS(start)}
}
