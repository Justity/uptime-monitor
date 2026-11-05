package notify

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

type fakeNotifier struct {
	name      string
	failUntil int32
	calls     atomic.Int32

	mu     sync.Mutex
	events []Event
}

func (f *fakeNotifier) Name() string { return f.name }

func (f *fakeNotifier) Notify(_ context.Context, e Event) error {
	n := f.calls.Add(1)
	if n <= f.failUntil {
		return errors.New("temporary failure")
	}
	f.mu.Lock()
	f.events = append(f.events, e)
	f.mu.Unlock()
	return nil
}

type fakeNotifyMetrics struct {
	mu      sync.Mutex
	records []string
}

func (m *fakeNotifyMetrics) RecordNotification(channel, result string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = append(m.records, channel+":"+result)
}

func TestMaintenance_Active(t *testing.T) {
	start := time.Date(2026, 11, 5, 2, 0, 0, 0, time.UTC)
	end := time.Date(2026, 11, 5, 3, 0, 0, 0, time.UTC)

	maint := NewMaintenance([]MaintenanceWindow{
		{Name: "db-only", Start: start, End: end, Monitors: []string{"db"}},
		{Name: "global", Start: start.Add(2 * time.Hour), End: end.Add(2 * time.Hour)},
	})

	if maint.Active("api", start.Add(10*time.Minute)) {
		t.Fatal("expected api not to be suppressed during db-only window")
	}
	if !maint.Active("db", start) {
		t.Fatal("expected db to be suppressed at window start")
	}
	if maint.Active("db", end) {
		t.Fatal("expected half-open [start, end) to stop suppressing at end")
	}
	if !maint.Active("api", start.Add(2*time.Hour+30*time.Minute)) {
		t.Fatal("expected global window to suppress any monitor")
	}
	var nilMaint *Maintenance
	if nilMaint.Active("api", start) {
		t.Fatal("nil Maintenance should never be active")
	}
}

func TestFormatText(t *testing.T) {
	t0 := time.Date(2026, 11, 5, 12, 0, 5, 0, time.UTC)
	t1 := t0.Add(5*time.Minute + 12*time.Second)

	opened := FormatText(Event{
		Kind:       monitor.EventIncidentOpened,
		Monitor:    monitor.Monitor{ID: "api", Name: "API Gateway", Target: "https://api.example.com"},
		Incident:   &monitor.Incident{ID: "inc_1234", StartedAt: t0, Cause: "unexpected status 503"},
		OccurredAt: t0,
	})
	if !strings.Contains(opened, "DOWN — API Gateway") || !strings.Contains(opened, "inc_1234") {
		t.Fatalf("unexpected opened text: %q", opened)
	}

	resolved := FormatText(Event{
		Kind:       monitor.EventIncidentResolved,
		Monitor:    monitor.Monitor{ID: "api", Name: "API Gateway", Target: "https://api.example.com"},
		Incident:   &monitor.Incident{ID: "inc_1234", StartedAt: t0, ResolvedAt: &t1},
		OccurredAt: t1,
	})
	if !strings.Contains(resolved, "RESOLVED — API Gateway") || !strings.Contains(resolved, "5m12s") {
		t.Fatalf("unexpected resolved text: %q", resolved)
	}
}

func TestDispatcher_RetriesSuppressionAndDrain(t *testing.T) {
	flaky := &fakeNotifier{name: "slack", failUntil: 2}
	met := &fakeNotifyMetrics{}

	maintStart := time.Date(2026, 11, 5, 1, 0, 0, 0, time.UTC)
	maint := NewMaintenance([]MaintenanceWindow{{
		Name: "planned", Start: maintStart, End: maintStart.Add(time.Hour), Monitors: []string{"suppressed-mon"},
	}})

	d := NewDispatcher(
		map[string]Notifier{"slack": flaky},
		[]string{"slack"},
		maint,
		met,
		nil,
		DispatcherOptions{QueueSize: 8, Attempts: 3, BaseBackoff: 5 * time.Millisecond, DrainTimeout: time.Second},
	)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.Run(ctx)
	}()

	d.Publish(Event{
		Kind:       monitor.EventIncidentOpened,
		Monitor:    monitor.Monitor{ID: "suppressed-mon", Name: "Suppressed"},
		OccurredAt: maintStart.Add(5 * time.Minute),
	})

	d.Publish(Event{
		Kind:       monitor.EventIncidentOpened,
		Monitor:    monitor.Monitor{ID: "api", Name: "API"},
		Incident:   &monitor.Incident{ID: "inc_1", StartedAt: maintStart.Add(2 * time.Hour)},
		OccurredAt: maintStart.Add(2 * time.Hour),
	})

	deadline := time.Now().Add(500 * time.Millisecond)
	for flaky.calls.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	<-done

	if flaky.calls.Load() != 3 {
		t.Fatalf("calls = %d, want 3", flaky.calls.Load())
	}

	met.mu.Lock()
	records := append([]string(nil), met.records...)
	met.mu.Unlock()
	if len(records) != 2 || records[0] != "slack:suppressed" || records[1] != "slack:sent" {
		t.Fatalf("unexpected notification metrics: %v", records)
	}
}

func TestDispatcher_NonBlockingOnFullQueue(t *testing.T) {
	slow := &fakeNotifier{name: "hook"}
	met := &fakeNotifyMetrics{}
	d := NewDispatcher(
		map[string]Notifier{"hook": slow},
		[]string{"hook"},
		nil,
		met,
		nil,
		DispatcherOptions{QueueSize: 1},
	)

	ev := Event{Kind: monitor.EventMonitorDegraded, Monitor: monitor.Monitor{ID: "api"}}
	d.Publish(ev) // fills queue of capacity 1
	d.Publish(ev) // must not block, drops and increments dropped metric

	met.mu.Lock()
	defer met.mu.Unlock()
	if len(met.records) != 1 || met.records[0] != "hook:dropped" {
		t.Fatalf("expected dropped metric, got %v", met.records)
	}
}
