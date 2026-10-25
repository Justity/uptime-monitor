package sqlstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/storage"
)

func TestLoadMigrations(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		files, err := loadMigrations(driver)
		if err != nil {
			t.Fatalf("loadMigrations(%s) error = %v", driver, err)
		}
		if len(files) == 0 || files[0].version != 1 {
			t.Fatalf("unexpected migrations for %s: %+v", driver, files)
		}
	}
}

func TestSQLiteStore(t *testing.T) {
	ctx := context.Background()
	dsn := "file:" + filepath.Join(t.TempDir(), "nested", "uptime.db")

	s, err := Open(ctx, "sqlite", dsn)
	if err != nil {
		t.Fatalf("Open(sqlite) error = %v", err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	}()

	runStoreSuite(t, s)
}

func TestPostgresStore(t *testing.T) {
	dsn := os.Getenv("UPTIME_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("UPTIME_TEST_POSTGRES_DSN not set")
	}

	ctx := context.Background()
	s, err := Open(ctx, "postgres", dsn)
	if err != nil {
		t.Fatalf("Open(postgres) error = %v", err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	}()

	runStoreSuite(t, s)
}

func runStoreSuite(t *testing.T, s storage.Store) {
	t.Helper()
	ctx := context.Background()

	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() first call error = %v", err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() second call error = %v", err)
	}
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping() error = %v", err)
	}

	m1 := monitor.Monitor{ID: "api", Name: "API", Type: monitor.TypeHTTP, Target: "https://api.example.com"}
	m2 := monitor.Monitor{ID: "db", Name: "DB TCP", Type: monitor.TypeTCP, Target: "127.0.0.1:5432"}
	if err := s.SyncMonitors(ctx, []monitor.Monitor{m1, m2}); err != nil {
		t.Fatalf("SyncMonitors() error = %v", err)
	}

	if err := s.SetMonitorPaused(ctx, "api", true); err != nil {
		t.Fatalf("SetMonitorPaused(api, true) error = %v", err)
	}
	if err := s.SetMonitorPaused(ctx, "missing", true); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("SetMonitorPaused(missing) = %v, want ErrNotFound", err)
	}

	if err := s.SyncMonitors(ctx, []monitor.Monitor{m1}); err != nil {
		t.Fatalf("SyncMonitors(second) error = %v", err)
	}
	recs, err := s.ListMonitorRecords(ctx)
	if err != nil {
		t.Fatalf("ListMonitorRecords() error = %v", err)
	}
	if len(recs) != 2 {
		t.Fatalf("len(recs) = %d, want 2", len(recs))
	}
	if recs[0].ID != "api" || !recs[0].Paused || recs[0].Archived {
		t.Fatalf("unexpected api record: %+v", recs[0])
	}
	if recs[1].ID != "db" || !recs[1].Archived {
		t.Fatalf("unexpected db record: %+v", recs[1])
	}

	day1 := time.Date(2026, 10, 21, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 10, 22, 10, 0, 0, 0, time.UTC)
	emptyStats, err := s.Stats(ctx, "api", day1, day2)
	if err != nil {
		t.Fatalf("empty Stats() error = %v", err)
	}
	if emptyStats.Total != 0 || emptyStats.AvgLatency != 0 {
		t.Fatalf("unexpected empty stats: %+v", emptyStats)
	}

	certExp := day2.Add(30 * 24 * time.Hour)
	results := []monitor.Result{
		{
			MonitorID:     "api",
			Status:        monitor.StatusUp,
			CheckedAt:     day1,
			Latency:       100 * time.Millisecond,
			StatusCode:    200,
			Message:       "ok",
			CertExpiresAt: &certExp,
		},
		{
			MonitorID:  "api",
			Status:     monitor.StatusDegraded,
			CheckedAt:  day1.Add(time.Minute),
			Latency:    300 * time.Millisecond,
			StatusCode: 200,
			Message:    "slow",
		},
		{
			MonitorID:  "api",
			Status:     monitor.StatusDown,
			CheckedAt:  day2,
			Latency:    200 * time.Millisecond,
			StatusCode: 503,
			Message:    "unexpected status 503",
		},
	}
	for _, r := range results {
		if err := s.SaveResult(ctx, r); err != nil {
			t.Fatalf("SaveResult() error = %v", err)
		}
	}

	listed, err := s.ListResults(ctx, "api", day1.Add(-time.Minute), day2.Add(time.Minute), 10)
	if err != nil {
		t.Fatalf("ListResults() error = %v", err)
	}
	if len(listed) != 3 {
		t.Fatalf("len(listed) = %d, want 3", len(listed))
	}
	if listed[0].Status != monitor.StatusDown || listed[2].CertExpiresAt == nil {
		t.Fatalf("unexpected ordering or cert expiry: %+v", listed)
	}

	st, err := s.Stats(ctx, "api", day1, day2)
	if err != nil {
		t.Fatalf("Stats() error = %v", err)
	}
	if st.Total != 3 || st.Up != 1 || st.Degraded != 1 || st.Down != 1 || st.AvgLatency != 200*time.Millisecond {
		t.Fatalf("unexpected Stats: %+v", st)
	}

	daily, err := s.DailyStats(ctx, "api", day1.Add(-time.Hour), day2.Add(time.Hour))
	if err != nil {
		t.Fatalf("DailyStats() error = %v", err)
	}
	if len(daily) != 2 || daily[0].Total != 2 || daily[1].Down != 1 {
		t.Fatalf("unexpected DailyStats: %+v", daily)
	}

	deleted, err := s.DeleteResultsBefore(ctx, day2)
	if err != nil {
		t.Fatalf("DeleteResultsBefore() error = %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2", deleted)
	}

	inc := monitor.Incident{
		ID:        "inc_0000000000000001",
		MonitorID: "api",
		StartedAt: day2,
		Cause:     "unexpected status 503",
	}
	if err := s.CreateIncident(ctx, inc); err != nil {
		t.Fatalf("CreateIncident() error = %v", err)
	}

	openList, err := s.ListIncidents(ctx, storage.IncidentFilter{MonitorID: "api", State: "open"})
	if err != nil || len(openList) != 1 {
		t.Fatalf("ListIncidents(open) = %+v, err=%v", openList, err)
	}

	if err := s.AcknowledgeIncident(ctx, inc.ID, "alice", day2.Add(time.Minute)); err != nil {
		t.Fatalf("AcknowledgeIncident() error = %v", err)
	}
	if err := s.AcknowledgeIncident(ctx, inc.ID, "bob", day2.Add(2*time.Minute)); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("second AcknowledgeIncident() = %v, want ErrConflict", err)
	}
	if err := s.AcknowledgeIncident(ctx, "inc_missing", "bob", day2); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("missing AcknowledgeIncident() = %v, want ErrNotFound", err)
	}

	if err := s.ResolveIncident(ctx, inc.ID, day2.Add(5*time.Minute)); err != nil {
		t.Fatalf("ResolveIncident() error = %v", err)
	}
	if err := s.ResolveIncident(ctx, "inc_missing", day2); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("missing ResolveIncident() = %v, want ErrNotFound", err)
	}

	gotInc, err := s.GetIncident(ctx, inc.ID)
	if err != nil {
		t.Fatalf("GetIncident() error = %v", err)
	}
	if gotInc.ResolvedAt == nil || gotInc.AcknowledgedBy != "alice" {
		t.Fatalf("unexpected incident after resolve+ack: %+v", gotInc)
	}

	resolvedList, err := s.ListIncidents(ctx, storage.IncidentFilter{State: "resolved"})
	if err != nil || len(resolvedList) != 1 {
		t.Fatalf("ListIncidents(resolved) = %+v, err=%v", resolvedList, err)
	}
}
