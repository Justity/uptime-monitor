package storage

import (
	"context"
	"sync"
	"testing"
	"time"
)

type fakePruner struct {
	mu      sync.Mutex
	cutoffs []time.Time
	deleted int64
}

func (f *fakePruner) DeleteResultsBefore(_ context.Context, t time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cutoffs = append(f.cutoffs, t)
	return f.deleted, nil
}

func TestPruneResults(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	fp := &fakePruner{deleted: 7}

	n, err := PruneResults(context.Background(), fp, 24*time.Hour, now)
	if err != nil {
		t.Fatalf("PruneResults() error = %v", err)
	}
	if n != 7 {
		t.Fatalf("deleted = %d, want 7", n)
	}
	wantCutoff := now.Add(-24 * time.Hour)
	if len(fp.cutoffs) != 1 || !fp.cutoffs[0].Equal(wantCutoff) {
		t.Fatalf("cutoffs = %v, want [%v]", fp.cutoffs, wantCutoff)
	}

	n, err = PruneResults(context.Background(), fp, 0, now)
	if err != nil || n != 0 || len(fp.cutoffs) != 1 {
		t.Fatalf("zero retention should be a no-op, got n=%d err=%v calls=%d", n, err, len(fp.cutoffs))
	}
}

func TestRunRetentionLoop(t *testing.T) {
	fp := &fakePruner{deleted: 2}
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() {
		defer close(done)
		RunRetentionLoop(ctx, fp, time.Hour, 15*time.Millisecond, nil)
	}()

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		fp.mu.Lock()
		calls := len(fp.cutoffs)
		fp.mu.Unlock()
		if calls >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	fp.mu.Lock()
	calls := len(fp.cutoffs)
	fp.mu.Unlock()
	if calls < 3 {
		t.Fatalf("expected at least 3 retention runs, got %d", calls)
	}
}
