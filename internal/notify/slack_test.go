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

func TestSlackNotifier(t *testing.T) {
	var (
		status      = http.StatusOK
		gotPayload  slackPayload
		gotContentT string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentT = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()

	sn := NewSlackNotifier("ops-slack", srv.URL, srv.Client())
	if sn.Name() != "ops-slack" {
		t.Fatalf("Name() = %q", sn.Name())
	}

	ev := Event{
		Kind:       monitor.EventMonitorDegraded,
		Monitor:    monitor.Monitor{ID: "api", Name: "API", Target: "https://api.example.com"},
		Result:     monitor.Result{Message: "latency 900ms exceeded threshold 500ms"},
		OccurredAt: time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC),
	}

	if err := sn.Notify(context.Background(), ev); err != nil {
		t.Fatalf("Notify() error = %v", err)
	}
	if gotContentT != "application/json" || !strings.Contains(gotPayload.Text, "DEGRADED — API") {
		t.Fatalf("unexpected slack delivery: ct=%q payload=%+v", gotContentT, gotPayload)
	}

	status = http.StatusInternalServerError
	if err := sn.Notify(context.Background(), ev); err == nil {
		t.Fatal("expected error on 500 response")
	}
}
