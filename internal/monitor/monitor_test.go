package monitor

import (
	"regexp"
	"testing"
	"time"
)

func TestTypeValid(t *testing.T) {
	for _, typ := range []Type{TypeHTTP, TypeTCP, TypeTLS, TypeDNS} {
		if !typ.Valid() {
			t.Fatalf("expected type %q to be valid", typ)
		}
	}
	if Type("icmp").Valid() {
		t.Fatal("expected unsupported type to be invalid")
	}
}

func TestIncidentDuration(t *testing.T) {
	start := time.Date(2026, 10, 4, 10, 0, 0, 0, time.UTC)
	openInc := Incident{ID: "inc_1", MonitorID: "api", StartedAt: start}
	if got := openInc.Duration(start.Add(5 * time.Minute)); got != 5*time.Minute {
		t.Fatalf("open duration = %v, want 5m", got)
	}
	if got := openInc.Duration(start.Add(-1 * time.Minute)); got != 0 {
		t.Fatalf("negative duration = %v, want 0", got)
	}

	resolvedAt := start.Add(2 * time.Minute)
	closedInc := Incident{ID: "inc_2", MonitorID: "api", StartedAt: start, ResolvedAt: &resolvedAt}
	if got := closedInc.Duration(start.Add(10 * time.Minute)); got != 2*time.Minute {
		t.Fatalf("resolved duration = %v, want 2m", got)
	}
}

func TestNewIncidentID(t *testing.T) {
	pattern := regexp.MustCompile(`^inc_[0-9a-f]{16}$`)
	seen := make(map[string]struct{}, 32)
	for range 32 {
		id, err := NewIncidentID()
		if err != nil {
			t.Fatalf("NewIncidentID() error = %v", err)
		}
		if !pattern.MatchString(id) {
			t.Fatalf("unexpected id format %q", id)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate id generated: %s", id)
		}
		seen[id] = struct{}{}
	}
}
