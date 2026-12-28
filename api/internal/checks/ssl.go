package checks

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

// rootPool, when set, replaces the system roots. Tests point it at a test CA.
var rootPool *x509.CertPool

func checkSSL(ctx context.Context, m *core.Monitor) core.Outcome {
	start := time.Now()
	fail := func(msg string) core.Outcome {
		return core.Outcome{OK: false, LatencyMS: latencyMS(start), Error: msg}
	}
	ctx, cancel := withTimeout(ctx, m)
	defer cancel()

	host, port := parseSSLTarget(m.Target)
	d := net.Dialer{Timeout: m.Timeout()}
	raw, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return fail("ssl error: " + err.Error())
	}
	tlsConn := tls.Client(raw, &tls.Config{ServerName: host, RootCAs: rootPool})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return fail("ssl error: " + err.Error())
	}
	defer tlsConn.Close()

	peers := tlsConn.ConnectionState().PeerCertificates
	if len(peers) == 0 {
		return fail("ssl error: no peer certificate")
	}
	latency := latencyMS(start)
	if msg := sslExpiryError(peers[0], configFloat(m.Config, "warn_days", 14), time.Now().UTC()); msg != "" {
		return core.Outcome{OK: false, LatencyMS: latency, Error: msg}
	}
	return core.Outcome{OK: true, LatencyMS: latency}
}

// parseSSLTarget: a non-numeric suffix after the last colon means the whole target is the host, port 443.
func parseSSLTarget(target string) (string, int) {
	i := strings.LastIndex(target, ":")
	portStr := ""
	if i >= 0 {
		portStr = target[i+1:]
	}
	if i < 0 || !allDigits(portStr) {
		return strings.Trim(target, "[]"), 443
	}
	n, err := strconv.Atoi(portStr)
	if err != nil {
		// Too large for an int: an invalid port makes the dial fail with a clear message.
		return strings.Trim(target[:i], "[]"), 70000
	}
	return strings.Trim(target[:i], "[]"), n
}

// sslExpiryError returns "" when the certificate lives at least warnDays whole days.
func sslExpiryError(cert *x509.Certificate, warnDays float64, now time.Time) string {
	days := int(math.Floor(cert.NotAfter.Sub(now).Seconds() / 86400))
	if float64(days) >= warnDays {
		return ""
	}
	date := cert.NotAfter.Format("2006-01-02")
	if days < 0 {
		return fmt.Sprintf("certificate expired %d days ago (%s)", -days, date)
	}
	return fmt.Sprintf("certificate expires in %d days (%s)", days, date)
}
