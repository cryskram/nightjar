package notify

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

// Overridable in tests so a local fake SMTP server can use a self-signed cert.
var emailTLSConfig *tls.Config

func sanitizeHeader(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, s)
}

type fact struct{ key, val string }

func emailFacts(message map[string]any) (string, []fact) {
	mon := messageMap(message, "monitor")
	inc := messageMap(message, "incident")
	state := "RECOVERED"
	if messageString(message, "event") == core.IncidentOpened {
		state = "DOWN"
	}
	orNA := func(s string) string {
		if s == "" {
			return "n/a"
		}
		return s
	}
	return state, []fact{
		{"Monitor", messageString(mon, "name")},
		{"Target", messageString(mon, "target")},
		{"Status", state},
		{"Cause", orNA(messageString(inc, "cause"))},
		{"Started at", orNA(messageString(inc, "started_at"))},
		{"Resolved at", orNA(messageString(inc, "resolved_at"))},
	}
}

func encodeSubject(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	var words []string
	var chunk []byte
	flush := func() {
		if len(chunk) > 0 {
			words = append(words, "=?UTF-8?B?"+base64.StdEncoding.EncodeToString(chunk)+"?=")
			chunk = nil
		}
	}
	for _, r := range s {
		b := []byte(string(r))
		if len(chunk)+len(b) > 42 {
			flush()
		}
		chunk = append(chunk, b...)
	}
	flush()
	return strings.Join(words, "\r\n ")
}

func encodePart(body string) (string, string) {
	if !strings.ContainsFunc(body, func(r rune) bool { return r > 126 }) {
		return "7bit", body
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	var lines []string
	for len(encoded) > 76 {
		lines = append(lines, encoded[:76])
		encoded = encoded[76:]
	}
	lines = append(lines, encoded)
	return "base64", strings.Join(lines, "\n")
}

func buildEmail(from string, to []string, subject string, rows []fact) string {
	var boundary string
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err == nil {
		boundary = hex.EncodeToString(raw[:])
	} else {
		boundary = strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	var plain strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&plain, "%s: %s\n", r.key, r.val)
	}
	var htmlBody strings.Builder
	htmlBody.WriteString("<html><body><p>" + html.EscapeString(subject) + "</p><ul>")
	for _, r := range rows {
		htmlBody.WriteString("<li><b>" + html.EscapeString(r.key) + ":</b> " + html.EscapeString(r.val) + "</li>")
	}
	htmlBody.WriteString("</ul></body></html>")

	plainEnc, plainBody := encodePart(plain.String())
	htmlEnc, htmlPart := encodePart(htmlBody.String())
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%q\r\n\r\n", from, strings.Join(to, ", "), encodeSubject(subject), boundary)
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: %s\r\n\r\n%s\r\n", boundary, plainEnc, plainBody)
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: %s\r\n\r\n%s\r\n--%s--\r\n", boundary, htmlEnc, htmlPart, boundary)
	return b.String()
}

func sendEmail(ctx context.Context, config, message map[string]any) error {
	toRaw, _ := stringConfig(config, "to")
	var to []string
	for _, addr := range strings.Split(toRaw, ",") {
		if addr = sanitizeHeader(strings.TrimSpace(addr)); addr != "" {
			to = append(to, addr)
		}
	}
	if len(to) == 0 {
		return fmt.Errorf("email notifier requires config['to']")
	}
	state, rows := emailFacts(message)
	subject := messageString(message, "text")
	if subject == "" {
		subject = fmt.Sprintf("[%s] %s", state, rows[0].val)
	}
	subject = sanitizeHeader(subject)
	from := sanitizeHeader(core.Env("SMTP_FROM", "nightjar@localhost"))
	host := core.Env("SMTP_HOST", "localhost")
	port := core.EnvInt("SMTP_PORT", 1025)

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	if !deadline.IsZero() {
		conn.SetDeadline(deadline)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer client.Close()
	if err := conn.SetDeadline(deadline); err != nil && !deadline.IsZero() {
		return err
	}
	toHeader := make([]string, len(to))
	for i, addr := range to {
		toHeader[i] = sanitizeHeader(addr)
	}
	if user := core.Env("SMTP_USER", ""); user != "" {
		cfg := emailTLSConfig
		if cfg == nil {
			cfg = &tls.Config{ServerName: host}
		}
		if err := client.StartTLS(cfg); err != nil {
			return err
		}
		if err := client.Auth(smtp.PlainAuth("", user, core.Env("SMTP_PASSWORD", ""), host)); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	for _, addr := range to {
		if err := client.Rcpt(addr); err != nil {
			return err
		}
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(buildEmail(from, toHeader, subject, rows))); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}
