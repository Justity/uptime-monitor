package statuspage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/engine"
	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/storage/sqlstore"
)

func TestStatusPage_RendersBannerGroupsBarsAndIncidents(t *testing.T) {
	ctx := context.Background()
	store, err := sqlstore.Open(ctx, "sqlite", "file:"+filepath.Join(t.TempDir(), "status.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	mons := []monitor.Monitor{
		{
			ID: "web", Name: "Customer Web", Type: monitor.TypeHTTP, Target: "https://web.example.com",
			Group: "Edge", Public: true, FailureThreshold: 1, RecoveryThreshold: 1,
		},
		{
			ID: "api", Name: "Public API", Type: monitor.TypeHTTP, Target: "https://api.example.com",
			Group: "Core", Public: true, FailureThreshold: 1, RecoveryThreshold: 1,
		},
		{
			ID: "secret-db", Name: "Internal DB", Type: monitor.TypeTCP, Target: "10.0.0.5:5432",
			Group: "Internal", Public: false, FailureThreshold: 1, RecoveryThreshold: 1,
		},
	}
	if err := store.SyncMonitors(ctx, mons); err != nil {
		t.Fatal(err)
	}

	eng := engine.New(store, nil, nil)
	eng.SetMonitors(mons)

	fixedNow := time.Date(2026, 11, 21, 15, 0, 0, 0, time.UTC)
	if err := eng.HandleResult(ctx, mons[0], monitor.Result{
		Status: monitor.StatusUp, CheckedAt: fixedNow.Add(-24 * time.Hour), Latency: 30 * time.Millisecond,
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.HandleResult(ctx, mons[1], monitor.Result{
		Status: monitor.StatusDown, CheckedAt: fixedNow.Add(-2 * time.Minute), Message: "connection timeout",
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.HandleResult(ctx, mons[2], monitor.Result{
		Status: monitor.StatusDown, CheckedAt: fixedNow.Add(-2 * time.Minute), Message: "private failure",
	}); err != nil {
		t.Fatal(err)
	}

	h := NewHandler(store, eng, nil, "Acme Platform Status", "Live reliability view")
	h.now = func() time.Time { return fixedNow }

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("unexpected content-type %q", ct)
	}

	body := rec.Body.String()
	for _, want := range []string{
		"Acme Platform Status",
		"Live reliability view",
		"Major outage", // 1 of 2 public monitors down => down*2 >= active
		"Edge",
		"Customer Web",
		"Core",
		"Public API",
		"connection timeout",
		"2026-11-20: Operational",
		"2026-11-21: Down",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("HTML missing %q", want)
		}
	}
	if strings.Contains(body, "Internal DB") || strings.Contains(body, "private failure") {
		t.Fatal("private monitor leaked onto public status page")
	}
	if gotBars := strings.Count(body, `class="bar bar-`); gotBars != 60 {
		t.Fatalf("expected 60 total bars (30 per public monitor), got %d", gotBars)
	}

	h.SetMetadata("Renamed Status", "New description")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/status", nil))
	if !strings.Contains(rec2.Body.String(), "Renamed Status") {
		t.Fatal("expected updated title after SetMetadata")
	}
}
