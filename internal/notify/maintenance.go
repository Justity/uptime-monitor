package notify

import (
	"slices"
	"time"
)

type MaintenanceWindow struct {
	Name     string
	Start    time.Time
	End      time.Time
	Monitors []string // Empty applies to all monitors.
}

type Maintenance struct {
	windows []MaintenanceWindow
}

func NewMaintenance(windows []MaintenanceWindow) *Maintenance {
	copied := make([]MaintenanceWindow, len(windows))
	for i, w := range windows {
		copied[i] = MaintenanceWindow{
			Name:     w.Name,
			Start:    w.Start.UTC(),
			End:      w.End.UTC(),
			Monitors: append([]string(nil), w.Monitors...),
		}
	}
	return &Maintenance{windows: copied}
}

func (m *Maintenance) Active(monitorID string, t time.Time) bool {
	if m == nil || len(m.windows) == 0 {
		return false
	}
	utc := t.UTC()
	for _, w := range m.windows {
		if utc.Before(w.Start) || !utc.Before(w.End) {
			continue
		}
		if len(w.Monitors) == 0 || slices.Contains(w.Monitors, monitorID) {
			return true
		}
	}
	return false
}
