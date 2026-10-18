package scheduler

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

func TestScheduler_RunsMonitorsAndStopsOnCancel(t *testing.T) {
	var count atomic.Int64
	s := New(func(_ context.Context, m monitor.Monitor) {
		if m.ID == "m1" {
			count.Add(1)
		}
	}, 2, nil)

	s.Sync([]monitor.Monitor{{
		ID:       "m1",
		Name:     "Monitor 1",
		Type:     monitor.TypeHTTP,
		Target:   "http://localhost:8080/healthz",
		Interval: 20 * time.Millisecond,
	}})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()

	deadline := time.Now().Add(500 * time.Millisecond)
	for count.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if count.Load() < 3 {
		cancel()
		<-done
		t.Fatalf("expected >= 3 runs, got %d", count.Load())
	}

	cancel()
	<-done

	afterCancel := count.Load()
	time.Sleep(50 * time.Millisecond)
	if count.Load() != afterCancel {
		t.Fatalf("expected no runs after cancel: before=%d after=%d", afterCancel, count.Load())
	}
}

func TestScheduler_PauseResumeAndSyncRemoval(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	s := New(func(_ context.Context, m monitor.Monitor) {
		mu.Lock()
		counts[m.ID]++
		mu.Unlock()
	}, 3, nil)

	getCount := func(id string) int {
		mu.Lock()
		defer mu.Unlock()
		return counts[id]
	}

	m1 := monitor.Monitor{ID: "m1", Interval: 20 * time.Millisecond}
	m2 := monitor.Monitor{ID: "m2", Interval: 20 * time.Millisecond}
	s.Sync([]monitor.Monitor{m1, m2})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()

	deadline := time.Now().Add(500 * time.Millisecond)
	for (getCount("m1") < 2 || getCount("m2") < 2) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if getCount("m1") < 2 || getCount("m2") < 2 {
		cancel()
		<-done
		t.Fatalf("initial counts too low: m1=%d m2=%d", getCount("m1"), getCount("m2"))
	}

	s.Pause("m1")
	time.Sleep(35 * time.Millisecond) // allow any in-flight job to drain
	pausedSnapshot := getCount("m1")
	time.Sleep(80 * time.Millisecond)
	if got := getCount("m1"); got != pausedSnapshot {
		cancel()
		<-done
		t.Fatalf("paused monitor m1 kept running: snapshot=%d got=%d", pausedSnapshot, got)
	}

	s.Resume("m1")
	deadline = time.Now().Add(500 * time.Millisecond)
	for getCount("m1") <= pausedSnapshot && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if getCount("m1") <= pausedSnapshot {
		cancel()
		<-done
		t.Fatal("resumed monitor m1 did not run again")
	}

	s.Sync([]monitor.Monitor{m1})
	time.Sleep(35 * time.Millisecond)
	removedSnapshot := getCount("m2")
	time.Sleep(80 * time.Millisecond)
	if got := getCount("m2"); got != removedSnapshot {
		cancel()
		<-done
		t.Fatalf("removed monitor m2 kept running: snapshot=%d got=%d", removedSnapshot, got)
	}

	cancel()
	<-done
}

func TestScheduler_SyncUpdatesChangedMonitor(t *testing.T) {
	var seenTargets sync.Map
	s := New(func(_ context.Context, m monitor.Monitor) {
		seenTargets.Store(m.Target, true)
	}, 2, nil)

	s.Sync([]monitor.Monitor{{
		ID:       "api",
		Target:   "http://v1",
		Interval: 20 * time.Millisecond,
	}})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, ok := seenTargets.Load("http://v1"); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	s.Sync([]monitor.Monitor{{
		ID:       "api",
		Target:   "http://v2",
		Interval: 20 * time.Millisecond,
	}})

	deadline = time.Now().Add(500 * time.Millisecond)
	var sawV2 bool
	for time.Now().Before(deadline) {
		if _, ok := seenTargets.Load("http://v2"); ok {
			sawV2 = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	if !sawV2 {
		t.Fatal("expected updated monitor target http://v2 to be scheduled")
	}
}
