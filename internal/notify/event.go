package notify

import (
	"context"
	"fmt"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

type EventKind = monitor.EventKind

type Event = monitor.Event

type Notifier interface {
	Name() string
	Notify(ctx context.Context, e Event) error
}

func FormatText(e Event) string {
	switch e.Kind {
	case monitor.EventIncidentOpened:
		incID := "unknown"
		started := e.OccurredAt
		cause := e.Result.Message
		if e.Incident != nil {
			incID = e.Incident.ID
			started = e.Incident.StartedAt
			if e.Incident.Cause != "" {
				cause = e.Incident.Cause
			}
		}
		if cause == "" {
			cause = "probe failed"
		}
		return fmt.Sprintf("🔴 DOWN — %s (%s)\nCause: %s\nIncident %s started %s",
			e.Monitor.Name,
			e.Monitor.Target,
			cause,
			incID,
			started.UTC().Format("15:04:05 UTC"),
		)

	case monitor.EventIncidentResolved:
		incID := "unknown"
		dur := "0s"
		resolvedAt := e.OccurredAt
		if e.Incident != nil {
			incID = e.Incident.ID
			dur = e.Incident.Duration(e.OccurredAt).Round(time.Second).String()
			if e.Incident.ResolvedAt != nil {
				resolvedAt = *e.Incident.ResolvedAt
			}
		}
		return fmt.Sprintf("✅ RESOLVED — %s (%s) after %s\nIncident %s resolved %s",
			e.Monitor.Name,
			e.Monitor.Target,
			dur,
			incID,
			resolvedAt.UTC().Format("15:04:05 UTC"),
		)

	case monitor.EventMonitorDegraded:
		detail := e.Result.Message
		if detail == "" {
			detail = "performance or TLS threshold breached"
		}
		return fmt.Sprintf("🟡 DEGRADED — %s (%s)\nDetail: %s\nObserved %s",
			e.Monitor.Name,
			e.Monitor.Target,
			detail,
			e.OccurredAt.UTC().Format("15:04:05 UTC"),
		)

	default:
		return fmt.Sprintf("ℹ️ %s — %s (%s): %s",
			e.Kind, e.Monitor.Name, e.Monitor.Target, e.Result.Message)
	}
}
