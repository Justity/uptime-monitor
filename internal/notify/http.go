package notify

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultNotifyTimeout = 10 * time.Second
	maxErrorSnippetBytes = 1024
)

func newDefaultHTTPClient() *http.Client {
	return &http.Client{Timeout: defaultNotifyTimeout}
}

func postJSON(
	ctx context.Context,
	client *http.Client,
	targetURL string,
	headers map[string]string,
	payload []byte,
) error {
	if client == nil {
		client = newDefaultHTTPClient()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Uptime-Guard/1.0")

	resp, err := client.Do(req) // #nosec G107,G704
	if err != nil {
		return fmt.Errorf("send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorSnippetBytes))
		return fmt.Errorf("unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorSnippetBytes))
	return nil
}
