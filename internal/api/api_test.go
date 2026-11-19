package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/config"
	"github.com/Justity/uptime-monitor/internal/engine"
	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/storage/sqlstore"
)

type fakePauser struct {
	paused map[string]bool
}

func (f *fakePauser) Pause(id string)         { f.paused[id] = true }
func (f *fakePauser) Resume(id string)        { delete(f.paused, id) }
func (f *fakePauser) IsPaused(id string) bool { return f.paused[id] }

func setupTestServer(t *testing.T, optsModifier func(*Options)) (*Server, *sqlstore.Store, *engine.Engine) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlstore.Open(ctx, "sqlite", "file:"+filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	mons := []monitor.Monitor{
		{
			ID: "public-api", Name: "Public API", Type: monitor.TypeHTTP,
			Target: "https://api.example.com/healthz", Interval: 30 * time.Second, Timeout: 5 * time.Second,
			FailureThreshold: 1, RecoveryThreshold: 1, Group: "Core", Public: true, SLOTarget: 99.9,
		},
		{
			ID: "internal-db", Name: "Internal DB", Type: monitor.TypeTCP,
			Target: "10.0.0.1:5432", Interval: 30 * time.Second, Timeout: 5 * time.Second,
			FailureThreshold: 1, RecoveryThreshold: 1, Group: "Private", Public: false, SLOTarget: 99.95,
		},
	}
	if err := store.SyncMonitors(ctx, mons); err != nil {
		t.Fatal(err)
	}

	eng := engine.New(store, nil, nil)
	eng.SetMonitors(mons)

	fixedNow := time.Date(2026, 11, 15, 14, 0, 0, 0, time.UTC)
	if err := eng.HandleResult(ctx, mons[0], monitor.Result{
		Status: monitor.StatusUp, CheckedAt: fixedNow.Add(-10 * time.Minute), Latency: 42 * time.Millisecond, StatusCode: 200, Message: "ok",
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.HandleResult(ctx, mons[1], monitor.Result{
		Status: monitor.StatusDown, CheckedAt: fixedNow.Add(-5 * time.Minute), Latency: 15 * time.Millisecond, Message: "connection refused",
	}); err != nil {
		t.Fatal(err)
	}

	opts := Options{
		Store:  store,
		Engine: eng,
		Pauser: &fakePauser{paused: make(map[string]bool)},
		Now:    func() time.Time { return fixedNow },
		Title:  "Test Status",
	}
	if optsModifier != nil {
		optsModifier(&opts)
	}
	return NewServer(opts), store, eng
}

func TestAPI_HealthAndReadiness(t *testing.T) {
	srv, store, _ := setupTestServer(t, nil)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Request-ID") == "" {
		t.Fatalf("healthz status=%d reqID=%q", rec.Code, rec.Header().Get("X-Request-ID"))
	}

	req = httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("readyz status=%d, body=%s", rec.Code, rec.Body.String())
	}

	_ = store.Close()
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 after store close, got %d", rec.Code)
	}
}

func TestAPI_MonitorsResultsUptimeAndIncidents(t *testing.T) {
	srv, _, _ := setupTestServer(t, nil)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var pubStatus struct {
		OverallStatus string           `json:"overall_status"`
		Monitors      []map[string]any `json:"monitors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pubStatus); err != nil {
		t.Fatal(err)
	}
	if pubStatus.OverallStatus != "operational" || len(pubStatus.Monitors) != 1 || pubStatus.Monitors[0]["id"] != "public-api" {
		t.Fatalf("unexpected public status payload: %+v", pubStatus)
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitors", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list monitors status=%d", rec.Code)
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitors/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	var errBody errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody.Error.Code != "not_found" {
		t.Fatalf("unexpected error envelope: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitors/public-api/results?limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("results status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitors/public-api/uptime?window=7d", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("uptime status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitors/public-api/uptime?window=99d", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid window, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/incidents?state=open", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("incidents status=%d", rec.Code)
	}
	var incList struct {
		Incidents []monitor.Incident `json:"incidents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &incList); err != nil || len(incList.Incidents) != 1 {
		t.Fatalf("expected 1 open incident, got %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/incidents/"+incList.Incidents[0].ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get incident status=%d", rec.Code)
	}
}

func TestAPI_PauseResumeAndAcknowledge(t *testing.T) {
	auth, err := NewAuthenticator(config.AuthConfig{
		Enabled: true,
		APIKeys: []config.APIKeyConfig{
			{Name: "ci-viewer", Role: "viewer", Key: "view-key"},
			{Name: "sre-alice", Role: "operator", Key: "op-key"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	srv, _, eng := setupTestServer(t, func(o *Options) {
		o.Auth = auth
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/monitors/public-api/pause", nil)
	req.Header.Set("Authorization", "Bearer view-key")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer pause status=%d, want 403", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/monitors/public-api/pause", nil)
	req.Header.Set("Authorization", "Bearer op-key")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator pause status=%d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/monitors/public-api", nil)
	req.Header.Set("Authorization", "Bearer view-key")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	var mv monitorView
	if err := json.Unmarshal(rec.Body.Bytes(), &mv); err != nil {
		t.Fatal(err)
	}
	if !mv.Paused || mv.Status != monitor.StatusPaused {
		t.Fatalf("expected monitor to appear paused, got %+v", mv)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/monitors/public-api/resume", nil)
	req.Header.Set("Authorization", "Bearer op-key")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator resume status=%d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/monitors/missing/pause", nil)
	req.Header.Set("Authorization", "Bearer op-key")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing pause status=%d, want 404", rec.Code)
	}

	snaps := eng.Snapshot()
	incID := snaps[1].OpenIncident.ID

	req = httptest.NewRequest(http.MethodPost, "/api/v1/incidents/"+incID+"/acknowledge", nil)
	req.Header.Set("Authorization", "Bearer op-key")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ack status=%d body=%s", rec.Code, rec.Body.String())
	}
	var acked monitor.Incident
	if err := json.Unmarshal(rec.Body.Bytes(), &acked); err != nil {
		t.Fatal(err)
	}
	if acked.AcknowledgedAt == nil || acked.AcknowledgedBy != "sre-alice" {
		t.Fatalf("unexpected acknowledged incident: %+v", acked)
	}

	if eng.Snapshot()[1].OpenIncident.AcknowledgedBy != "sre-alice" {
		t.Fatal("expected Engine.Snapshot() to reflect acknowledgement")
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/incidents/"+incID+"/acknowledge", strings.NewReader(`{"by":"bob"}`))
	req.Header.Set("Authorization", "Bearer op-key")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate ack status=%d, want 409", rec.Code)
	}
}
