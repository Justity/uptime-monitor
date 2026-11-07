package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

func TestTelegramNotifier(t *testing.T) {
	var (
		gotPath    string
		gotPayload telegramPayload
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if r.URL.Query().Get("fail") == "1" || strings.Contains(gotPath, "bad-token") {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"ok":false}`))
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
			t.Errorf("decode body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tn := NewTelegramNotifier("oncall-tg", "secret123", "-10042", srv.URL, srv.Client())
	if tn.Name() != "oncall-tg" {
		t.Fatalf("Name() = %q", tn.Name())
	}

	now := time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
	ev := Event{
		Kind:       monitor.EventIncidentOpened,
		Monitor:    monitor.Monitor{ID: "api", Name: "API <Prod>", Target: "https://api.example.com?a=1&b=2"},
		Incident:   &monitor.Incident{ID: "inc_1", StartedAt: now, Cause: "503 <err>"},
		OccurredAt: now,
	}

	if err := tn.Notify(context.Background(), ev); err != nil {
		t.Fatalf("Notify() error = %v", err)
	}
	if gotPath != "/botsecret123/sendMessage" {
		t.Fatalf("path = %q, want /botsecret123/sendMessage", gotPath)
	}
	if gotPayload.ChatID != "-10042" || gotPayload.ParseMode != "HTML" || !gotPayload.DisableWebPagePreview {
		t.Fatalf("unexpected payload metadata: %+v", gotPayload)
	}
	if !strings.Contains(gotPayload.Text, "&lt;Prod&gt;") || !strings.Contains(gotPayload.Text, "&amp;b=2") {
		t.Fatalf("expected HTML-escaped text, got %q", gotPayload.Text)
	}

	bad := NewTelegramNotifier("oncall-tg", "bad-token", "-10042", srv.URL, srv.Client())
	if err := bad.Notify(context.Background(), ev); err == nil {
		t.Fatal("expected error on non-2xx response")
	}
}
