package engine

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/storage"
)

type Dispatcher interface {
	Publish(monitor.Event)
}

type Metrics interface {
	RecordCheck(m monitor.Monitor, r monitor.Result)
	SetOpenIncidents(count int)
}

type MonitorStatus struct {
	Monitor      monitor.Monitor   `json:"monitor"`
	Status       monitor.Status    `json:"status"`
	LastResult   *monitor.Result   `json:"last_result,omitempty"`
	OpenIncident *monitor.Incident `json:"open_incident,omitempty"`
}

type entry struct {
	state State
	last  *monitor.Result
	open  *monitor.Incident
}

type Engine struct {
	store      storage.Store
	dispatcher Dispatcher
	metrics    Metrics
	clock      func() time.Time

	mu       sync.RWMutex
	order    []string
	monitors map[string]monitor.Monitor
	states   map[string]*entry
	locks    map[string]*sync.Mutex
}

func New(store storage.Store, dispatcher Dispatcher, metrics Metrics) *Engine {
	return &Engine{
		store:      store,
		dispatcher: dispatcher,
		metrics:    metrics,
		clock:      func() time.Time { return time.Now().UTC() },
		monitors:   make(map[string]monitor.Monitor),
		states:     make(map[string]*entry),
		locks:      make(map[string]*sync.Mutex),
	}
}

func (e *Engine) SetMonitors(monitors []monitor.Monitor) {
	e.mu.Lock()
	defer e.mu.Unlock()

	nextOrder := make([]string, 0, len(monitors))
	nextMonitors := make(map[string]monitor.Monitor, len(monitors))
	nextStates := make(map[string]*entry, len(monitors))

	for _, m := range monitors {
		nextOrder = append(nextOrder, m.ID)
		nextMonitors[m.ID] = m
		if existing, ok := e.states[m.ID]; ok {
			nextStates[m.ID] = existing
		} else {
			nextStates[m.ID] = &entry{state: State{Status: monitor.StatusUnknown}}
		}
	}

	e.order = nextOrder
	e.monitors = nextMonitors
	e.states = nextStates
}

func (e *Engine) Restore(ctx context.Context) error {
	openIncidents, err := e.store.ListIncidents(ctx, storage.IncidentFilter{
		State: "open",
		Limit: 10000,
	})
	if err != nil {
		return fmt.Errorf("restore open incidents: %w", err)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	for _, inc := range openIncidents {
		mon, exists := e.monitors[inc.MonitorID]
		if !exists {
			continue
		}
		ent := e.states[inc.MonitorID]
		if ent == nil {
			ent = &entry{}
			e.states[inc.MonitorID] = ent
		}
		incCopy := cloneIncident(&inc)
		ent.open = incCopy
		ent.state = State{
			Status:              monitor.StatusDown,
			ConsecutiveFailures: max(1, mon.FailureThreshold),
		}
	}

	if e.metrics != nil {
		e.metrics.SetOpenIncidents(e.openIncidentCountLocked())
	}
	return nil
}

func (e *Engine) HandleResult(ctx context.Context, m monitor.Monitor, r monitor.Result) error {
	r.MonitorID = m.ID
	if r.CheckedAt.IsZero() {
		r.CheckedAt = e.clock().UTC()
	}

	monLock := e.lockFor(m.ID)
	monLock.Lock()
	defer monLock.Unlock()

	if err := e.store.SaveResult(ctx, r); err != nil {
		return fmt.Errorf("save result: %w", err)
	}

	e.mu.RLock()
	ent, exists := e.states[m.ID]
	var prev State
	var openInc *monitor.Incident
	if exists {
		prev = ent.state
		openInc = cloneIncident(ent.open)
	} else {
		prev = State{Status: monitor.StatusUnknown}
	}
	e.mu.RUnlock()

	nextState, tr := Evaluate(prev, r, m)
	occurredAt := r.CheckedAt

	var event *monitor.Event
	var nextOpen = openInc

	switch tr {
	case TransitionIncidentOpened:
		incID, err := monitor.NewIncidentID()
		if err != nil {
			return err
		}
		cause := r.Message
		if cause == "" {
			cause = "health check failed"
		}
		inc := monitor.Incident{
			ID:        incID,
			MonitorID: m.ID,
			StartedAt: occurredAt,
			Cause:     cause,
		}
		if err := e.store.CreateIncident(ctx, inc); err != nil {
			return fmt.Errorf("create incident: %w", err)
		}
		nextOpen = cloneIncident(&inc)
		event = &monitor.Event{
			Kind:       monitor.EventIncidentOpened,
			Monitor:    m,
			Incident:   cloneIncident(&inc),
			Result:     r,
			OccurredAt: occurredAt,
		}

	case TransitionIncidentResolved:
		if openInc != nil {
			if err := e.store.ResolveIncident(ctx, openInc.ID, occurredAt); err != nil {
				return fmt.Errorf("resolve incident: %w", err)
			}
			resolved := *openInc
			resolved.ResolvedAt = &occurredAt
			nextOpen = nil
			event = &monitor.Event{
				Kind:       monitor.EventIncidentResolved,
				Monitor:    m,
				Incident:   &resolved,
				Result:     r,
				OccurredAt: occurredAt,
			}
		}

	case TransitionDegraded:
		event = &monitor.Event{
			Kind:       monitor.EventMonitorDegraded,
			Monitor:    m,
			Result:     r,
			OccurredAt: occurredAt,
		}
	}

	e.mu.Lock()
	target := e.states[m.ID]
	if target == nil {
		target = &entry{}
		e.states[m.ID] = target
	}
	rCopy := r
	target.state = nextState
	target.last = &rCopy
	target.open = nextOpen
	openCount := e.openIncidentCountLocked()
	e.mu.Unlock()

	if e.metrics != nil {
		e.metrics.RecordCheck(m, r)
		if tr == TransitionIncidentOpened || tr == TransitionIncidentResolved {
			e.metrics.SetOpenIncidents(openCount)
		}
	}

	if event != nil && e.dispatcher != nil {
		e.dispatcher.Publish(*event)
	}

	return nil
}

func (e *Engine) MarkAcknowledged(id, by string, at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ent := range e.states {
		if ent.open != nil && ent.open.ID == id {
			t := at.UTC()
			ent.open.AcknowledgedAt = &t
			ent.open.AcknowledgedBy = by
			return
		}
	}
}

func (e *Engine) Snapshot() []MonitorStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()

	out := make([]MonitorStatus, 0, len(e.order))
	for _, id := range e.order {
		m, ok := e.monitors[id]
		if !ok {
			continue
		}
		ent := e.states[id]
		st := MonitorStatus{
			Monitor: m,
			Status:  monitor.StatusUnknown,
		}
		if ent != nil {
			st.Status = ent.state.Status
			if ent.last != nil {
				r := *ent.last
				st.LastResult = &r
			}
			if ent.open != nil {
				st.OpenIncident = cloneIncident(ent.open)
			}
		}
		out = append(out, st)
	}
	return out
}

func (e *Engine) lockFor(id string) *sync.Mutex {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, ok := e.locks[id]
	if !ok {
		l = &sync.Mutex{}
		e.locks[id] = l
	}
	return l
}

func (e *Engine) openIncidentCountLocked() int {
	count := 0
	for _, ent := range e.states {
		if ent.open != nil {
			count++
		}
	}
	return count
}

func cloneIncident(inc *monitor.Incident) *monitor.Incident {
	if inc == nil {
		return nil
	}
	c := *inc
	if inc.ResolvedAt != nil {
		t := *inc.ResolvedAt
		c.ResolvedAt = &t
	}
	if inc.AcknowledgedAt != nil {
		t := *inc.AcknowledgedAt
		c.AcknowledgedAt = &t
	}
	return &c
}
