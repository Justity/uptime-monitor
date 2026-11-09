package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

func TestWebhookNotifier(t *testing.T) {
	var (
		gotBody      []byte
		gotEventHdr  string
		gotSigHdr    string
		gotCustomHdr string
		respCode     = http.StatusAccepted
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEventHdr = r.Header.Get("X-Uptime-Event")
		gotSigHdr = r.Header.Get("X-Uptime-Signature")
		gotCustomHdr = r.Header.Get("X-Environment")
		var err error
		gotBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(respCode)
	}))
	defer srv.Close()

	secret := "whsec_test_123"
	wn := NewWebhookNotifier("pager", srv.URL, secret, map[string]string{
		"X-Environment": "production",
	}, srv.Client())
	if wn.Name() != "pager" {
		t.Fatalf("Name() = %q", wn.Name())
	}

	now := time.Date(2026, 11, 9, 12, 30, 0, 0, time.UTC)
	ev := Event{
		Kind: monitor.EventIncidentOpened,
		Monitor: monitor.Monitor{
			ID:     "checkout-api",
			Name:   "Checkout API",
			Type:   monitor.TypeHTTP,
			Target: "https://api.example.com/healthz",
		},
		Incident:   &monitor.Incident{ID: "inc_abcdef0123456789", MonitorID: "checkout-api", StartedAt: now, Cause: "503"},
		Result:     monitor.Result{MonitorID: "checkout-api", Status: monitor.StatusDown, CheckedAt: now, Latency: 250 * time.Millisecond, StatusCode: 503, Message: "503"},
		OccurredAt: now,
	}

	if err := wn.Notify(context.Background(), ev); err != nil {
		t.Fatalf("Notify() error = %v", err)
	}

	if gotEventHdr != "incident.opened" || gotCustomHdr != "production" {
		t.Fatalf("unexpected headers: event=%q custom=%q", gotEventHdr, gotCustomHdr)
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(gotBody)
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if gotSigHdr != wantSig {
		t.Fatalf("signature = %q, want %q", gotSigHdr, wantSig)
	}

	var decoded webhookPayload
	if err := json.Unmarshal(gotBody, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if decoded.Monitor.ID != "checkout-api" || decoded.Incident == nil || decoded.Incident.ID != "inc_abcdef0123456789" {
		t.Fatalf("unexpected decoded payload: %+v", decoded)
	}

	unsigned := NewWebhookNotifier("pager-unsigned", srv.URL, "", nil, srv.Client())
	respCode = http.StatusBadRequest
	if err := unsigned.Notify(context.Background(), ev); err == nil {
		t.Fatal("expected error on 400 response")
	}
	if gotSigHdr != "" {
		t.Fatalf("expected empty signature when secret is unset, got %q", gotSigHdr)
	}
}
