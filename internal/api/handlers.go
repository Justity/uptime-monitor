package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Justity/uptime-monitor/internal/engine"
	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/report"
	"github.com/Justity/uptime-monitor/internal/storage"
	"github.com/Justity/uptime-monitor/internal/version"
)

type monitorView struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Type              monitor.Type      `json:"type"`
	Target            string            `json:"target"`
	Interval          string            `json:"interval"`
	Timeout           string            `json:"timeout"`
	FailureThreshold  int               `json:"failure_threshold"`
	RecoveryThreshold int               `json:"recovery_threshold"`
	Group             string            `json:"group,omitempty"`
	Public            bool              `json:"public"`
	Tags              map[string]string `json:"tags,omitempty"`
	SLOTarget         float64           `json:"slo_target"`
	Status            monitor.Status    `json:"status"`
	Paused            bool              `json:"paused"`
	LastResult        *monitor.Result   `json:"last_result,omitempty"`
	OpenIncident      *monitor.Incident `json:"open_incident,omitempty"`
}

func toMonitorView(st engine.MonitorStatus, pauser Pauser) monitorView {
	effStatus, paused := effectiveStatus(st, pauser)
	return monitorView{
		ID:                st.Monitor.ID,
		Name:              st.Monitor.Name,
		Type:              st.Monitor.Type,
		Target:            st.Monitor.Target,
		Interval:          st.Monitor.Interval.String(),
		Timeout:           st.Monitor.Timeout.String(),
		FailureThreshold:  st.Monitor.FailureThreshold,
		RecoveryThreshold: st.Monitor.RecoveryThreshold,
		Group:             st.Monitor.Group,
		Public:            st.Monitor.Public,
		Tags:              st.Monitor.Tags,
		SLOTarget:         st.Monitor.SLOTarget,
		Status:            effStatus,
		Paused:            paused,
		LastResult:        st.LastResult,
		OpenIncident:      st.OpenIncident,
	}
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": version.Version,
	})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if s.opts.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "storage not configured")
		return
	}
	if err := s.opts.Store.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "storage ping failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(s.opts.OpenAPISpec)
}

func (s *Server) handlePublicStatus(w http.ResponseWriter, r *http.Request) {
	now := s.opts.Now().UTC()
	from30d := now.Add(-30 * 24 * time.Hour)
	snapshots := s.opts.Engine.Snapshot()

	type publicMonitor struct {
		ID            string         `json:"id"`
		Name          string         `json:"name"`
		Type          monitor.Type   `json:"type"`
		Target        string         `json:"target"`
		Group         string         `json:"group,omitempty"`
		Status        monitor.Status `json:"status"`
		SLOTarget     float64        `json:"slo_target"`
		Uptime30d     float64        `json:"uptime_30d"`
		LastCheckedAt *time.Time     `json:"last_checked_at,omitempty"`
		LatencyMs     *int64         `json:"latency_ms,omitempty"`
	}

	var (
		publicMonitors = make([]publicMonitor, 0)
		activeInc      = make([]monitor.Incident, 0)
		activeCount    int
		downCount      int
		degradedCount  int
	)

	for _, st := range snapshots {
		if !st.Monitor.Public {
			continue
		}
		effStatus, paused := effectiveStatus(st, s.opts.Pauser)
		if !paused {
			activeCount++
			switch effStatus {
			case monitor.StatusDown:
				downCount++
			case monitor.StatusDegraded:
				degradedCount++
			}
		}

		uptime30d := 100.0
		if s.opts.Store != nil {
			if stats, err := s.opts.Store.Stats(r.Context(), st.Monitor.ID, from30d, now); err == nil {
				uptime30d = report.Uptime(stats)
			}
		}

		pm := publicMonitor{
			ID:        st.Monitor.ID,
			Name:      st.Monitor.Name,
			Type:      st.Monitor.Type,
			Target:    st.Monitor.Target,
			Group:     st.Monitor.Group,
			Status:    effStatus,
			SLOTarget: st.Monitor.SLOTarget,
			Uptime30d: uptime30d,
		}
		if st.LastResult != nil {
			t := st.LastResult.CheckedAt.UTC()
			ms := st.LastResult.Latency.Milliseconds()
			pm.LastCheckedAt = &t
			pm.LatencyMs = &ms
		}
		publicMonitors = append(publicMonitors, pm)

		if st.OpenIncident != nil {
			activeInc = append(activeInc, *st.OpenIncident)
		}
	}

	overall := computeOverallStatus(activeCount, downCount, degradedCount)
	title, desc := s.statusMetadata()

	writeJSON(w, http.StatusOK, map[string]any{
		"overall_status":   overall,
		"title":            title,
		"description":      desc,
		"generated_at":     now,
		"monitors":         publicMonitors,
		"active_incidents": activeInc,
	})
}

func computeOverallStatus(active, down, degraded int) string {
	switch {
	case active > 0 && (down == active || down*2 >= active):
		return "major_outage"
	case down > 0:
		return "partial_outage"
	case degraded > 0:
		return "degraded"
	default:
		return "operational"
	}
}

func (s *Server) handleListMonitors(w http.ResponseWriter, _ *http.Request) {
	snapshots := s.opts.Engine.Snapshot()
	views := make([]monitorView, 0, len(snapshots))
	for _, st := range snapshots {
		views = append(views, toMonitorView(st, s.opts.Pauser))
	}
	writeJSON(w, http.StatusOK, map[string]any{"monitors": views})
}

func (s *Server) handleGetMonitor(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st, ok := s.findMonitor(id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "monitor not found")
		return
	}
	writeJSON(w, http.StatusOK, toMonitorView(st, s.opts.Pauser))
}

func (s *Server) handleListResults(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.findMonitor(id); !ok {
		writeError(w, http.StatusNotFound, "not_found", "monitor not found")
		return
	}

	now := s.opts.Now().UTC()
	to := now
	from := now.Add(-time.Hour)
	limit := 100

	q := r.URL.Query()
	if raw := q.Get("to"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid 'to' RFC3339 timestamp")
			return
		}
		to = parsed.UTC()
		if q.Get("from") == "" {
			from = to.Add(-time.Hour)
		}
	}
	if raw := q.Get("from"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid 'from' RFC3339 timestamp")
			return
		}
		from = parsed.UTC()
	}
	if from.After(to) {
		writeError(w, http.StatusBadRequest, "bad_request", "'from' must not be after 'to'")
		return
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "bad_request", "limit must be a positive integer")
			return
		}
		if n > 1000 {
			n = 1000
		}
		limit = n
	}

	results, err := s.opts.Store.ListResults(r.Context(), id, from, to, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to load check results")
		return
	}
	if results == nil {
		results = []monitor.Result{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"monitor_id": id,
		"from":       from,
		"to":         to,
		"results":    results,
	})
}

func (s *Server) handleMonitorUptime(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st, ok := s.findMonitor(id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "monitor not found")
		return
	}

	windowParam := r.URL.Query().Get("window")
	if windowParam == "" {
		windowParam = "24h"
	}

	var windowDur time.Duration
	switch windowParam {
	case "24h":
		windowDur = 24 * time.Hour
	case "7d":
		windowDur = 7 * 24 * time.Hour
	case "30d":
		windowDur = 30 * 24 * time.Hour
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "window must be one of 24h, 7d, or 30d")
		return
	}

	now := s.opts.Now().UTC()
	stats, err := s.opts.Store.Stats(r.Context(), id, now.Add(-windowDur), now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to compute stats")
		return
	}

	uptime := report.Uptime(stats)
	budget := report.ComputeErrorBudget(st.Monitor.SLOTarget, uptime, windowDur)

	writeJSON(w, http.StatusOK, map[string]any{
		"monitor_id":     id,
		"window":         windowParam,
		"slo_target":     st.Monitor.SLOTarget,
		"uptime_percent": uptime,
		"stats":          stats,
		"error_budget":   budget,
	})
}

func (s *Server) handleListIncidents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := q.Get("state")
	switch state {
	case "", "open", "resolved":
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "state must be open or resolved")
		return
	}

	limit := 100
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "bad_request", "limit must be a positive integer")
			return
		}
		if n > 1000 {
			n = 1000
		}
		limit = n
	}

	incidents, err := s.opts.Store.ListIncidents(r.Context(), storage.IncidentFilter{
		MonitorID: q.Get("monitor_id"),
		State:     state,
		Limit:     limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to list incidents")
		return
	}
	if incidents == nil {
		incidents = []monitor.Incident{}
	}

	writeJSON(w, http.StatusOK, map[string]any{"incidents": incidents})
}

func (s *Server) handleGetIncident(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inc, err := s.opts.Store.GetIncident(r.Context(), id)
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "incident not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to load incident")
		return
	}
	writeJSON(w, http.StatusOK, inc)
}

func (s *Server) handlePauseMonitor(w http.ResponseWriter, r *http.Request) {
	s.handleSetPaused(w, r, true)
}

func (s *Server) handleResumeMonitor(w http.ResponseWriter, r *http.Request) {
	s.handleSetPaused(w, r, false)
}

func (s *Server) handleSetPaused(w http.ResponseWriter, r *http.Request, paused bool) {
	id := r.PathValue("id")
	if _, ok := s.findMonitor(id); !ok {
		writeError(w, http.StatusNotFound, "not_found", "monitor not found")
		return
	}
	if err := s.opts.Store.SetMonitorPaused(r.Context(), id, paused); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "monitor not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to update monitor pause state")
		return
	}

	action := "monitor.resume"
	if s.opts.Pauser != nil {
		if paused {
			s.opts.Pauser.Pause(id)
			action = "monitor.pause"
		} else {
			s.opts.Pauser.Resume(id)
		}
	} else if paused {
		action = "monitor.pause"
	}

	s.audit(r, action, id)
	writeJSON(w, http.StatusOK, map[string]any{
		"id":     id,
		"paused": paused,
	})
}

func (s *Server) handleAcknowledgeIncident(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	var req struct {
		By string `json:"by"`
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 8192))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "failed to read request body")
		return
	}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON request body")
			return
		}
	}

	by := strings.TrimSpace(req.By)
	if by == "" {
		by = IdentityFromContext(r.Context()).Name
	}

	now := s.opts.Now().UTC()
	err = s.opts.Store.AcknowledgeIncident(r.Context(), id, by, now)
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "incident not found")
		return
	}
	if errors.Is(err, storage.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", "incident already acknowledged")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to acknowledge incident")
		return
	}

	s.opts.Engine.MarkAcknowledged(id, by, now)
	s.audit(r, "incident.acknowledge", id)

	updated, err := s.opts.Store.GetIncident(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to reload acknowledged incident")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminReload(w http.ResponseWriter, r *http.Request) {
	if s.opts.Reloader == nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "reload handler is not configured")
		return
	}
	if err := s.opts.Reloader(r.Context()); err != nil {
		writeError(w, http.StatusBadRequest, "reload_failed", err.Error())
		return
	}
	s.audit(r, "config.reload", "config")
	writeJSON(w, http.StatusOK, map[string]string{"status": "reloaded"})
}

func (s *Server) findMonitor(id string) (engine.MonitorStatus, bool) {
	for _, st := range s.opts.Engine.Snapshot() {
		if st.Monitor.ID == id {
			return st, true
		}
	}
	return engine.MonitorStatus{}, false
}
