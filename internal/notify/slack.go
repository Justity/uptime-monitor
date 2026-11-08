package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

type SlackNotifier struct {
	name       string
	webhookURL string
	client     *http.Client
}

func NewSlackNotifier(name, webhookURL string, client *http.Client) *SlackNotifier {
	if client == nil {
		client = newDefaultHTTPClient()
	}
	return &SlackNotifier{
		name:       name,
		webhookURL: webhookURL,
		client:     client,
	}
}

func (s *SlackNotifier) Name() string { return s.name }

type slackPayload struct {
	Text string `json:"text"`
}

func (s *SlackNotifier) Notify(ctx context.Context, e Event) error {
	payload, err := json.Marshal(slackPayload{Text: FormatText(e)})
	if err != nil {
		return fmt.Errorf("marshal slack payload: %w", err)
	}
	return postJSON(ctx, s.client, s.webhookURL, nil, payload)
}
