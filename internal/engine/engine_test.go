package engine

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/storage"
	"github.com/Justity/uptime-monitor/internal/storage/sqlstore"
)

type fakeDispatcher struct {
	mu     sync.Mutex
	events []monitor.Event
}

func (f *fakeDispatcher) Publish(e monitor.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, e)
}

type fakeMetrics struct {
	mu            sync.Mutex
	checks        int
	openIncidents int
}

func (m *fakeMetrics) RecordCheck(_ monitor.Monitor, _ monitor.Result) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checks++
}

func (m *fakeMetrics) SetOpenIncidents(count int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.openIncidents = count
}

func TestEngine_IncidentLifecycleAndRestore(t *testing.T) {
	ctx := context.Background()
	store, err := sqlstore.Open(ctx, "sqlite", "file:"+filepath.Join(t.TempDir(), "engine.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	mon := monitor.Monitor{
		ID:                "api",
		Name:              "Core API",
		Type:              monitor.TypeHTTP,
		Target:            "https://api.example.com/healthz",
		FailureThreshold:  2,
		RecoveryThreshold: 1,
	}
	if err := store.SyncMonitors(ctx, []monitor.Monitor{mon}); err != nil {
		t.Fatalf("SyncMonitors() error = %v", err)
	}

	disp := &fakeDispatcher{}
	met := &fakeMetrics{}
	eng := New(store, disp, met)
	eng.SetMonitors([]monitor.Monitor{mon})

	base := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)

	if err := eng.HandleResult(ctx, mon, monitor.Result{
		Status: monitor.StatusDegraded, CheckedAt: base, Latency: 900 * time.Millisecond, Message: "slow",
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.HandleResult(ctx, mon, monitor.Result{
		Status: monitor.StatusDown, CheckedAt: base.Add(10 * time.Second), Message: "503",
	}); err != nil {
		t.Fatal(err)
	}
	if len(disp.events) != 1 || disp.events[0].Kind != monitor.EventMonitorDegraded {
		t.Fatalf("unexpected events after 1 failure: %+v", disp.events)
	}

	if err := eng.HandleResult(ctx, mon, monitor.Result{
		Status: monitor.StatusDown, CheckedAt: base.Add(20 * time.Second), Message: "unexpected status 503",
	}); err != nil {
		t.Fatal(err)
	}
	if len(disp.events) != 2 || disp.events[1].Kind != monitor.EventIncidentOpened || disp.events[1].Incident == nil {
		t.Fatalf("expected incident.opened event, got %+v", disp.events)
	}
	if met.openIncidents != 1 || met.checks != 3 {
		t.Fatalf("unexpected metrics: %+v", met)
	}

	snap := eng.Snapshot()
	if len(snap) != 1 || snap[0].Status != monitor.StatusDown || snap[0].OpenIncident == nil {
		t.Fatalf("unexpected snapshot while down: %+v", snap)
	}

	disp2 := &fakeDispatcher{}
	met2 := &fakeMetrics{}
	eng2 := New(store, disp2, met2)
	eng2.SetMonitors([]monitor.Monitor{mon})
	if err := eng2.Restore(ctx); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if met2.openIncidents != 1 {
		t.Fatalf("restored open incidents = %d, want 1", met2.openIncidents)
	}
	snap2 := eng2.Snapshot()
	if snap2[0].Status != monitor.StatusDown || snap2[0].OpenIncident == nil {
		t.Fatalf("unexpected snapshot after Restore: %+v", snap2)
	}

	if err := eng2.HandleResult(ctx, mon, monitor.Result{
		Status: monitor.StatusUp, CheckedAt: base.Add(60 * time.Second), StatusCode: 200, Message: "ok",
	}); err != nil {
		t.Fatal(err)
	}
	if len(disp2.events) != 1 || disp2.events[0].Kind != monitor.EventIncidentResolved {
		t.Fatalf("expected incident.resolved event, got %+v", disp2.events)
	}
	if met2.openIncidents != 0 {
		t.Fatalf("expected 0 open incidents after recovery, got %d", met2.openIncidents)
	}

	openInDB, err := store.ListIncidents(ctx, storage.IncidentFilter{State: "open"})
	if err != nil || len(openInDB) != 0 {
		t.Fatalf("expected 0 open incidents in DB, got %+v (err=%v)", openInDB, err)
	}
	resolvedInDB, err := store.ListIncidents(ctx, storage.IncidentFilter{State: "resolved"})
	if err != nil || len(resolvedInDB) != 1 {
		t.Fatalf("expected 1 resolved incident in DB, got %+v (err=%v)", resolvedInDB, err)
	}
}
