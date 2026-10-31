package engine

import (
	"testing"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

func TestEvaluate(t *testing.T) {
	mon := monitor.Monitor{
		ID:                "api",
		FailureThreshold:  2,
		RecoveryThreshold: 2,
	}

	type step struct {
		name           string
		result         monitor.Status
		wantStatus     monitor.Status
		wantTransition Transition
		wantFailures   int
		wantSuccesses  int
	}

	scenarios := []struct {
		name  string
		steps []step
	}{
		{
			name: "transient single failure suppressed then degrades and recovers",
			steps: []step{
				{"initial up", monitor.StatusUp, monitor.StatusUp, TransitionNone, 0, 1},
				{"single down below threshold", monitor.StatusDown, monitor.StatusUp, TransitionNone, 1, 0},
				{"back to up resets failures", monitor.StatusUp, monitor.StatusUp, TransitionNone, 0, 1},
				{"becomes degraded", monitor.StatusDegraded, monitor.StatusDegraded, TransitionDegraded, 0, 2},
				{"remains degraded without repeat transition", monitor.StatusDegraded, monitor.StatusDegraded, TransitionNone, 0, 3},
				{"returns to up", monitor.StatusUp, monitor.StatusUp, TransitionNone, 0, 4},
			},
		},
		{
			name: "incident opens and resists flapping recovery",
			steps: []step{
				{"first down from unknown", monitor.StatusDown, monitor.StatusUnknown, TransitionNone, 1, 0},
				{"second down opens incident", monitor.StatusDown, monitor.StatusDown, TransitionIncidentOpened, 2, 0},
				{"third down stays down", monitor.StatusDown, monitor.StatusDown, TransitionNone, 3, 0},
				{"first up not yet recovered", monitor.StatusUp, monitor.StatusDown, TransitionNone, 0, 1},
				{"flap down resets recovery counter", monitor.StatusDown, monitor.StatusDown, TransitionNone, 1, 0},
				{"first up again", monitor.StatusUp, monitor.StatusDown, TransitionNone, 0, 1},
				{"second up resolves incident", monitor.StatusUp, monitor.StatusUp, TransitionIncidentResolved, 0, 2},
			},
		},
		{
			name: "recovers directly into degraded state",
			steps: []step{
				{"down 1", monitor.StatusDown, monitor.StatusUnknown, TransitionNone, 1, 0},
				{"down 2 opens", monitor.StatusDown, monitor.StatusDown, TransitionIncidentOpened, 2, 0},
				{"degraded 1", monitor.StatusDegraded, monitor.StatusDown, TransitionNone, 0, 1},
				{"degraded 2 resolves", monitor.StatusDegraded, monitor.StatusDegraded, TransitionIncidentResolved, 0, 2},
			},
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			var state State
			for _, st := range sc.steps {
				var tr Transition
				state, tr = Evaluate(state, monitor.Result{Status: st.result}, mon)
				if state.Status != st.wantStatus || tr != st.wantTransition ||
					state.ConsecutiveFailures != st.wantFailures || state.ConsecutiveSuccesses != st.wantSuccesses {
					t.Fatalf("step %q: got state=%+v transition=%s, want status=%s tr=%s fail=%d succ=%d",
						st.name, state, tr, st.wantStatus, st.wantTransition, st.wantFailures, st.wantSuccesses)
				}
			}
		})
	}
}
