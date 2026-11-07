package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"
)

const defaultTelegramBaseURL = "https://api.telegram.org"

type TelegramNotifier struct {
	name     string
	botToken string
	chatID   string
	apiURL   string
	client   *http.Client
}

func NewTelegramNotifier(name, botToken, chatID, apiURL string, client *http.Client) *TelegramNotifier {
	if apiURL == "" {
		apiURL = defaultTelegramBaseURL
	}
	if client == nil {
		client = newDefaultHTTPClient()
	}
	return &TelegramNotifier{
		name:     name,
		botToken: botToken,
		chatID:   chatID,
		apiURL:   strings.TrimRight(apiURL, "/"),
		client:   client,
	}
}

func (t *TelegramNotifier) Name() string { return t.name }

type telegramPayload struct {
	ChatID                string `json:"chat_id"`
	Text                  string `json:"text"`
	ParseMode             string `json:"parse_mode"`
	DisableWebPagePreview bool   `json:"disable_web_page_preview"`
}

func (t *TelegramNotifier) Notify(ctx context.Context, e Event) error {
	payload, err := json.Marshal(telegramPayload{
		ChatID:                t.chatID,
		Text:                  html.EscapeString(FormatText(e)),
		ParseMode:             "HTML",
		DisableWebPagePreview: true,
	})
	if err != nil {
		return fmt.Errorf("marshal telegram payload: %w", err)
	}

	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", t.apiURL, t.botToken)
	return postJSON(ctx, t.client, endpoint, nil, payload)
}
