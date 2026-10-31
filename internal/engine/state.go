package engine

import "github.com/Justity/uptime-monitor/internal/monitor"

type Transition string

const (
	TransitionNone             Transition = "none"
	TransitionIncidentOpened   Transition = "incident_opened"
	TransitionIncidentResolved Transition = "incident_resolved"
	TransitionDegraded         Transition = "degraded"
)

type State struct {
	Status               monitor.Status
	ConsecutiveFailures  int
	ConsecutiveSuccesses int
}

func Evaluate(prev State, r monitor.Result, m monitor.Monitor) (State, Transition) {
	failThreshold := max(1, m.FailureThreshold)
	recoveryThreshold := max(1, m.RecoveryThreshold)

	if prev.Status == "" {
		prev.Status = monitor.StatusUnknown
	}

	next := prev
	if r.Status == monitor.StatusDown {
		next.ConsecutiveFailures++
		next.ConsecutiveSuccesses = 0

		if prev.Status != monitor.StatusDown && next.ConsecutiveFailures >= failThreshold {
			next.Status = monitor.StatusDown
			return next, TransitionIncidentOpened
		}
		return next, TransitionNone
	}

	// Up or degraded both count as reachable/recovered checks.
	next.ConsecutiveSuccesses++
	next.ConsecutiveFailures = 0

	if prev.Status == monitor.StatusDown {
		if next.ConsecutiveSuccesses >= recoveryThreshold {
			next.Status = r.Status
			return next, TransitionIncidentResolved
		}
		return next, TransitionNone
	}

	next.Status = r.Status
	if r.Status == monitor.StatusDegraded && prev.Status != monitor.StatusDegraded {
		return next, TransitionDegraded
	}
	return next, TransitionNone
}
