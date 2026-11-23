package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/Justity/uptime-monitor/internal/engine"
	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/storage"
)

type EngineReader interface {
	Snapshot() []engine.MonitorStatus
	MarkAcknowledged(id, by string, at time.Time)
}

type Pauser interface {
	Pause(id string)
	Resume(id string)
	IsPaused(id string) bool
}

type Options struct {
	Store       storage.Store
	Engine      EngineReader
	Pauser      Pauser
	Auth        *Authenticator
	Logger      *slog.Logger
	Now         func() time.Time
	Title       string
	Description string
	Metrics     http.Handler
	StatusPage  http.Handler
	OpenAPISpec []byte
	Reloader    func(context.Context) error
}

type Server struct {
	opts    Options
	auth    *Authenticator
	handler http.Handler

	metaMu      sync.RWMutex
	title       string
	description string
}

func NewServer(opts Options) *Server {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.Title == "" {
		opts.Title = "Uptime Guard Status"
	}

	s := &Server{
		opts:        opts,
		auth:        opts.Auth,
		title:       opts.Title,
		description: opts.Description,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)
	mux.HandleFunc("GET /api/v1/status", s.handlePublicStatus)

	if opts.Metrics != nil {
		mux.Handle("GET /metrics", opts.Metrics)
	}
	if opts.StatusPage != nil {
		mux.Handle("GET /status", opts.StatusPage)
	}
	if len(opts.OpenAPISpec) > 0 {
		mux.HandleFunc("GET /api/v1/openapi.yaml", s.handleOpenAPI)
	}

	mux.HandleFunc("GET /api/v1/monitors", s.requireRole(RoleViewer, s.handleListMonitors))
	mux.HandleFunc("GET /api/v1/monitors/{id}", s.requireRole(RoleViewer, s.handleGetMonitor))
	mux.HandleFunc("GET /api/v1/monitors/{id}/results", s.requireRole(RoleViewer, s.handleListResults))
	mux.HandleFunc("GET /api/v1/monitors/{id}/uptime", s.requireRole(RoleViewer, s.handleMonitorUptime))
	mux.HandleFunc("POST /api/v1/monitors/{id}/pause", s.requireRole(RoleOperator, s.handlePauseMonitor))
	mux.HandleFunc("POST /api/v1/monitors/{id}/resume", s.requireRole(RoleOperator, s.handleResumeMonitor))
	mux.HandleFunc("GET /api/v1/incidents", s.requireRole(RoleViewer, s.handleListIncidents))
	mux.HandleFunc("GET /api/v1/incidents/{id}", s.requireRole(RoleViewer, s.handleGetIncident))
	mux.HandleFunc("POST /api/v1/incidents/{id}/acknowledge", s.requireRole(RoleOperator, s.handleAcknowledgeIncident))
	mux.HandleFunc("POST /api/v1/admin/reload", s.requireRole(RoleAdmin, s.handleAdminReload))

	s.handler = s.withRequestID(s.withAccessLog(s.withRecover(mux)))
	return s
}

func (s *Server) SetStatusMetadata(title, description string) {
	s.metaMu.Lock()
	if title != "" {
		s.title = title
	}
	s.description = description
	s.metaMu.Unlock()
}

func (s *Server) statusMetadata() (string, string) {
	s.metaMu.RLock()
	defer s.metaMu.RUnlock()
	return s.title, s.description
}

func (s *Server) Handler() http.Handler {
	return s.handler
}

type errorEnvelope struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorEnvelope{
		Error: errorDetail{
			Code:    code,
			Message: message,
		},
	})
}

func effectiveStatus(st engine.MonitorStatus, pauser Pauser) (monitor.Status, bool) {
	paused := pauser != nil && pauser.IsPaused(st.Monitor.ID)
	if paused {
		return monitor.StatusPaused, true
	}
	return st.Status, false
}
