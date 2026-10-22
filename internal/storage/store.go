package storage

import (
	"context"
	"errors"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

type MonitorRecord struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Type     monitor.Type `json:"type"`
	Target   string       `json:"target"`
	Paused   bool         `json:"paused"`
	Archived bool         `json:"archived"`
}

type Stats struct {
	Total      int64         `json:"total"`
	Up         int64         `json:"up"`
	Degraded   int64         `json:"degraded"`
	Down       int64         `json:"down"`
	AvgLatency time.Duration `json:"avg_latency"`
}

type DayStats struct {
	Day        time.Time     `json:"day"`
	Total      int64         `json:"total"`
	Up         int64         `json:"up"`
	Degraded   int64         `json:"degraded"`
	Down       int64         `json:"down"`
	AvgLatency time.Duration `json:"avg_latency"`
}

type IncidentFilter struct {
	MonitorID string
	State     string // "open", "resolved", or ""
	Limit     int
}

type Store interface {
	Migrate(ctx context.Context) error
	Ping(ctx context.Context) error
	Close() error

	SyncMonitors(ctx context.Context, monitors []monitor.Monitor) error
	ListMonitorRecords(ctx context.Context) ([]MonitorRecord, error)
	SetMonitorPaused(ctx context.Context, id string, paused bool) error

	SaveResult(ctx context.Context, res monitor.Result) error
	ListResults(ctx context.Context, monitorID string, from, to time.Time, limit int) ([]monitor.Result, error)
	Stats(ctx context.Context, monitorID string, from, to time.Time) (Stats, error)
	DailyStats(ctx context.Context, monitorID string, from, to time.Time) ([]DayStats, error)

	CreateIncident(ctx context.Context, inc monitor.Incident) error
	ResolveIncident(ctx context.Context, id string, at time.Time) error
	AcknowledgeIncident(ctx context.Context, id, by string, at time.Time) error
	GetIncident(ctx context.Context, id string) (monitor.Incident, error)
	ListIncidents(ctx context.Context, filter IncidentFilter) ([]monitor.Incident, error)

	DeleteResultsBefore(ctx context.Context, t time.Time) (int64, error)
}
