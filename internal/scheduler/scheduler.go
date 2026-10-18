package scheduler

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"reflect"
	"sync"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

const maxInitialJitter = 5 * time.Second

type Runner func(ctx context.Context, m monitor.Monitor)

type monitorEntry struct {
	mon    monitor.Monitor
	cancel context.CancelFunc
	done   chan struct{}
}

type Scheduler struct {
	runner  Runner
	workers int
	logger  *slog.Logger

	mu       sync.Mutex
	running  bool
	runCtx   context.Context
	jobs     chan monitor.Monitor
	monitors map[string]*monitorEntry
	paused   map[string]bool

	loopWG   sync.WaitGroup
	workerWG sync.WaitGroup
}

func New(runner Runner, workers int, logger *slog.Logger) *Scheduler {
	if workers < 1 {
		workers = 1
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{
		runner:   runner,
		workers:  workers,
		logger:   logger,
		monitors: make(map[string]*monitorEntry),
		paused:   make(map[string]bool),
	}
}

func (s *Scheduler) Run(ctx context.Context) {
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	jobs := make(chan monitor.Monitor, s.workers*2)

	s.mu.Lock()
	s.running = true
	s.runCtx = runCtx
	s.jobs = jobs

	for i := 0; i < s.workers; i++ {
		s.workerWG.Add(1)
		go s.runWorker(runCtx, jobs)
	}
	for _, entry := range s.monitors {
		s.startLoopLocked(entry)
	}
	s.mu.Unlock()

	<-ctx.Done()

	s.mu.Lock()
	s.running = false
	for _, entry := range s.monitors {
		if entry.cancel != nil {
			entry.cancel()
		}
	}
	s.mu.Unlock()

	cancelRun()
	s.loopWG.Wait()
	close(jobs)
	s.workerWG.Wait()
}

func (s *Scheduler) Sync(monitors []monitor.Monitor) {
	desired := make(map[string]monitor.Monitor, len(monitors))
	for _, m := range monitors {
		desired[m.ID] = m
	}

	var toWait []chan struct{}

	s.mu.Lock()
	for id, entry := range s.monitors {
		next, exists := desired[id]
		if !exists {
			if entry.cancel != nil {
				entry.cancel()
				toWait = append(toWait, entry.done)
			}
			delete(s.monitors, id)
			continue
		}
		if !reflect.DeepEqual(entry.mon, next) {
			if entry.cancel != nil {
				entry.cancel()
				toWait = append(toWait, entry.done)
			}
			entry.mon = next
			entry.cancel = nil
			entry.done = nil
			if s.running {
				s.startLoopLocked(entry)
			}
		}
	}

	for id, m := range desired {
		if _, exists := s.monitors[id]; !exists {
			entry := &monitorEntry{mon: m}
			s.monitors[id] = entry
			if s.running {
				s.startLoopLocked(entry)
			}
		}
	}
	s.mu.Unlock()

	for _, done := range toWait {
		if done != nil {
			<-done
		}
	}
}

func (s *Scheduler) Pause(id string) {
	s.mu.Lock()
	s.paused[id] = true
	s.mu.Unlock()
}

func (s *Scheduler) Resume(id string) {
	s.mu.Lock()
	delete(s.paused, id)
	s.mu.Unlock()
}

func (s *Scheduler) IsPaused(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused[id]
}

func (s *Scheduler) startLoopLocked(entry *monitorEntry) {
	loopCtx, cancel := context.WithCancel(s.runCtx)
	done := make(chan struct{})
	entry.cancel = cancel
	entry.done = done
	jobs := s.jobs
	mon := entry.mon

	s.loopWG.Add(1)
	go s.runMonitorLoop(loopCtx, mon, jobs, done)
}

func (s *Scheduler) runMonitorLoop(ctx context.Context, m monitor.Monitor, jobs chan<- monitor.Monitor, done chan struct{}) {
	defer s.loopWG.Done()
	defer close(done)

	interval := m.Interval
	if interval <= 0 {
		interval = time.Second
	}

	jitterMax := min(interval, maxInitialJitter)
	if jitterMax > 0 {
		jitter := time.Duration(rand.Int64N(int64(jitterMax))) // #nosec G404
		timer := time.NewTimer(jitter)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}

	s.enqueueIfActive(ctx, m, jobs)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.enqueueIfActive(ctx, m, jobs) {
				return
			}
		}
	}
}

func (s *Scheduler) enqueueIfActive(ctx context.Context, m monitor.Monitor, jobs chan<- monitor.Monitor) bool {
	if s.IsPaused(m.ID) {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case jobs <- m:
		return true
	}
}

func (s *Scheduler) runWorker(ctx context.Context, jobs <-chan monitor.Monitor) {
	defer s.workerWG.Done()
	for m := range jobs {
		s.runner(ctx, m)
	}
}
