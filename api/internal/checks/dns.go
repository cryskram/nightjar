package checks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

var dnsTypes = map[string]bool{"A": true, "AAAA": true, "CNAME": true, "MX": true, "TXT": true, "NS": true}

func checkDNS(ctx context.Context, m *core.Monitor) core.Outcome {
	start := time.Now()
	fail := func(msg string) core.Outcome {
		return core.Outcome{OK: false, LatencyMS: latencyMS(start), Error: msg}
	}
	rdtype := strings.ToUpper(strings.TrimSpace(configString(m.Config, "record_type", "A")))
	if !dnsTypes[rdtype] {
		return fail("unsupported record type")
	}

	ctx, cancel := withTimeout(ctx, m)
	defer cancel()
	resolver, capture := dnsResolver(m)
	texts, err := resolveTexts(ctx, resolver, m.Target, rdtype)
	if err != nil {
		var dnsErr *net.DNSError
		switch {
		case isTimeout(ctx, err):
			return fail(timeoutError(m))
		case errors.As(err, &dnsErr) && dnsErr.IsNotFound && capture.sawNXDOMAIN():
			return fail("NXDOMAIN")
		case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
			return fail("no answer for " + rdtype)
		default:
			return fail(fmt.Sprintf("%s: %s", errorTypeName(err), err.Error()))
		}
	}
	if len(texts) == 0 {
		return fail("no answer for " + rdtype)
	}
	if v, present := m.Config["expected"]; present && v != nil {
		expected := fmt.Sprint(v)
		if s, ok := v.(string); ok {
			expected = s
		}
		found := false
		for _, text := range texts {
			if normDNS(text) == normDNS(expected) {
				found = true
				break
			}
		}
		if !found {
			return fail(fmt.Sprintf("expected %s not in [%s]", expected, strings.Join(texts, ", ")))
		}
	}
	return core.Outcome{OK: true, LatencyMS: latencyMS(start)}
}

func errorTypeName(err error) string {
	t := reflect.TypeOf(err)
	if t == nil {
		return "Error"
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Name()
}

// dnsCapture records response RCODEs seen on UDP reads: Go's resolver reports
// both NXDOMAIN and NODATA as IsNotFound, so the RCODE is the only way to
// tell "NXDOMAIN" from "no answer".
type dnsCapture struct {
	mu     sync.Mutex
	rcodes []byte
}

func (c *dnsCapture) sawNXDOMAIN() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.rcodes {
		if r == 3 {
			return true
		}
	}
	return false
}

type captureConn struct {
	net.Conn
	pkt     net.PacketConn
	capture *dnsCapture
}

func (c *captureConn) record(p []byte, n int) {
	if n >= 4 {
		c.capture.mu.Lock()
		c.capture.rcodes = append(c.capture.rcodes, p[3]&0x0f)
		c.capture.mu.Unlock()
	}
}

func (c *captureConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.record(p, n)
	return n, err
}

// ReadFrom/WriteTo keep this a net.PacketConn: Go's resolver picks its
// packet round-trip only when the conn implements it.
func (c *captureConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, a, err := c.pkt.ReadFrom(p)
	c.record(p, n)
	return n, a, err
}

func (c *captureConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	return c.pkt.WriteTo(p, addr)
}

// dnsResolver honours a custom nameserver (host or host:port) through Dial.
func dnsResolver(m *core.Monitor) (*net.Resolver, *dnsCapture) {
	capture := &dnsCapture{}
	server := ""
	if ns, ok := m.Config["nameserver"].(string); ok && strings.TrimSpace(ns) != "" {
		server = ns
		if _, _, err := net.SplitHostPort(server); err != nil {
			server = net.JoinHostPort(strings.Trim(server, "[]"), "53")
		}
	}
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		if server != "" {
			address = server
		}
		var d net.Dialer
		conn, err := d.DialContext(ctx, network, address)
		if err != nil || !strings.HasPrefix(network, "udp") {
			return conn, err
		}
		pkt, ok := conn.(net.PacketConn)
		if !ok {
			return conn, nil
		}
		return &captureConn{Conn: conn, pkt: pkt, capture: capture}, nil
	}}
	return resolver, capture
}

func withDot(name string) string {
	if strings.HasSuffix(name, ".") {
		return name
	}
	return name + "."
}

func resolveTexts(ctx context.Context, r *net.Resolver, target, rdtype string) ([]string, error) {
	switch rdtype {
	case "A", "AAAA":
		addrs, err := r.LookupIPAddr(ctx, target)
		if err != nil {
			return nil, err
		}
		var texts []string
		for _, a := range addrs {
			is4 := a.IP.To4() != nil
			if (rdtype == "A" && is4) || (rdtype == "AAAA" && !is4 && a.IP.To16() != nil) {
				texts = append(texts, a.IP.String())
			}
		}
		return texts, nil
	case "CNAME":
		name, err := r.LookupCNAME(ctx, target)
		if err != nil {
			return nil, err
		}
		if name == "" || normDNS(name) == normDNS(target) { // Go answers with the name itself when there is no CNAME
			return nil, nil
		}
		return []string{withDot(name)}, nil
	case "MX":
		records, err := r.LookupMX(ctx, target)
		if err != nil {
			return nil, err
		}
		texts := make([]string, len(records))
		for i, rec := range records {
			texts[i] = fmt.Sprintf("%d %s", rec.Pref, withDot(rec.Host))
		}
		return texts, nil
	case "NS":
		records, err := r.LookupNS(ctx, target)
		if err != nil {
			return nil, err
		}
		texts := make([]string, len(records))
		for i, rec := range records {
			texts[i] = withDot(rec.Host)
		}
		return texts, nil
	case "TXT":
		records, err := r.LookupTXT(ctx, target)
		if err != nil {
			return nil, err
		}
		texts := make([]string, len(records))
		for i, rec := range records {
			texts[i] = quoteTXT(rec)
		}
		return texts, nil
	}
	return nil, fmt.Errorf("unsupported record type %s", rdtype)
}

// quoteTXT formats a TXT record as one quoted string.
func quoteTXT(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}
