package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

type WebhookNotifier struct {
	name    string
	url     string
	secret  string
	headers map[string]string
	client  *http.Client
}

func NewWebhookNotifier(name, url, secret string, headers map[string]string, client *http.Client) *WebhookNotifier {
	if client == nil {
		client = newDefaultHTTPClient()
	}
	copiedHeaders := make(map[string]string, len(headers))
	for k, v := range headers {
		copiedHeaders[k] = v
	}
	return &WebhookNotifier{
		name:    name,
		url:     url,
		secret:  secret,
		headers: copiedHeaders,
		client:  client,
	}
}

func (w *WebhookNotifier) Name() string { return w.name }

type webhookMonitorPayload struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Type   monitor.Type `json:"type"`
	Target string       `json:"target"`
}

type webhookResultPayload struct {
	Status     monitor.Status `json:"status"`
	CheckedAt  time.Time      `json:"checked_at"`
	LatencyMs  int64          `json:"latency_ms"`
	StatusCode int            `json:"status_code,omitempty"`
	Message    string         `json:"message,omitempty"`
}

type webhookPayload struct {
	Event      EventKind             `json:"event"`
	OccurredAt time.Time             `json:"occurred_at"`
	Monitor    webhookMonitorPayload `json:"monitor"`
	Incident   *monitor.Incident     `json:"incident,omitempty"`
	Result     webhookResultPayload  `json:"result"`
}

func (w *WebhookNotifier) Notify(ctx context.Context, e Event) error {
	payload, err := json.Marshal(webhookPayload{
		Event:      e.Kind,
		OccurredAt: e.OccurredAt.UTC(),
		Monitor: webhookMonitorPayload{
			ID:     e.Monitor.ID,
			Name:   e.Monitor.Name,
			Type:   e.Monitor.Type,
			Target: e.Monitor.Target,
		},
		Incident: e.Incident,
		Result: webhookResultPayload{
			Status:     e.Result.Status,
			CheckedAt:  e.Result.CheckedAt.UTC(),
			LatencyMs:  e.Result.Latency.Milliseconds(),
			StatusCode: e.Result.StatusCode,
			Message:    e.Result.Message,
		},
	})
	if err != nil {
		return fmt.Errorf("marshal webhook payload: %w", err)
	}

	headers := make(map[string]string, len(w.headers)+2)
	for k, v := range w.headers {
		headers[k] = v
	}
	headers["X-Uptime-Event"] = string(e.Kind)
	if w.secret != "" {
		mac := hmac.New(sha256.New, []byte(w.secret))
		mac.Write(payload)
		headers["X-Uptime-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}

	return postJSON(ctx, w.client, w.url, headers, payload)
}
