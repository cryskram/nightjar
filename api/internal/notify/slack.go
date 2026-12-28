package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/cryskram/nightjar/internal/core"
)

var slackClient = &http.Client{
	Timeout: 5 * time.Second,
	Transport: &http.Transport{
		DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	},
}

func messageMap(message map[string]any, key string) map[string]any {
	if m, ok := message[key].(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func messageString(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return s
	}
	if v, exists := m[key]; exists && v != nil {
		return fmt.Sprint(v)
	}
	return ""
}

func slackBlocks(message map[string]any) []map[string]any {
	emoji := ":information_source:"
	switch messageString(message, "event") {
	case core.IncidentOpened:
		emoji = ":red_circle:"
	case core.IncidentResolved:
		emoji = ":large_green_circle:"
	}
	mon := messageMap(message, "monitor")
	inc := messageMap(message, "incident")
	section := fmt.Sprintf("*Monitor:* %s\n*Target:* %s", messageString(mon, "name"), messageString(mon, "target"))
	if cause := messageString(inc, "cause"); cause != "" {
		section += "\n*Cause:* " + cause
	}
	when := ""
	if started := messageString(inc, "started_at"); started != "" {
		when = "Started: " + started
	}
	if resolved := messageString(inc, "resolved_at"); resolved != "" {
		when += " | Resolved: " + resolved
	}
	header := emoji + " " + messageString(message, "text")
	if runes := []rune(header); len(runes) > 150 {
		header = string(runes[:150])
	}
	return []map[string]any{
		{"type": "header", "text": map[string]any{"type": "plain_text", "text": header}},
		{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": section}},
		{"type": "context", "elements": []map[string]any{{"type": "mrkdwn", "text": when}}},
	}
}

func sendSlack(ctx context.Context, config, message map[string]any) error {
	url, _ := config["webhook_url"].(string)
	if url == "" {
		return fmt.Errorf("slack channel requires config.webhook_url")
	}
	payload := map[string]any{"text": messageString(message, "text"), "blocks": slackBlocks(message)}
	for _, key := range []string{"channel", "username"} {
		if v, ok := config[key]; ok && v != nil && fmt.Sprint(v) != "" {
			payload[key] = v
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := slackClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("slack returned %s", resp.Status)
	}
	return nil
}
