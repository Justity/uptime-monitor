package statuspage

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"sync"
	"time"

	"github.com/Justity/uptime-monitor/internal/engine"
	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/report"
	"github.com/Justity/uptime-monitor/internal/storage"
)

//go:embed templates/status.html
var templatesFS embed.FS

var statusTmpl = template.Must(template.ParseFS(templatesFS, "templates/status.html"))

type Store interface {
	Stats(ctx context.Context, monitorID string, from, to time.Time) (storage.Stats, error)
	DailyStats(ctx context.Context, monitorID string, from, to time.Time) ([]storage.DayStats, error)
}

type EngineReader interface {
	Snapshot() []engine.MonitorStatus
}

type Pauser interface {
	IsPaused(id string) bool
}

type Handler struct {
	store  Store
	engine EngineReader
	pauser Pauser
	now    func() time.Time

	mu          sync.RWMutex
	title       string
	description string
}

func NewHandler(store Store, eng EngineReader, pauser Pauser, title, description string) *Handler {
	if title == "" {
		title = "Uptime Guard Status"
	}
	return &Handler{
		store:       store,
		engine:      eng,
		pauser:      pauser,
		now:         func() time.Time { return time.Now().UTC() },
		title:       title,
		description: description,
	}
}

func (h *Handler) SetMetadata(title, description string) {
	h.mu.Lock()
	if title != "" {
		h.title = title
	}
	h.description = description
	h.mu.Unlock()
}

type dayBar struct {
	State string
	Title string
}

type monitorItem struct {
	Name      string
	Status    string
	Uptime30d string
	Bars      []dayBar
}

type monitorGroup struct {
	Name     string
	Monitors []monitorItem
}

type incidentView struct {
	ID           string
	MonitorName  string
	Cause        string
	StartedAt    string
	Duration     string
	Acknowledged bool
}

type pageData struct {
	Title         string
	Description   string
	OverallClass  string
	OverallBanner string
	GeneratedAt   string
	Groups        []monitorGroup
	Incidents     []incidentView
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	now := h.now().UTC()
	from30d := now.Add(-30 * 24 * time.Hour)

	h.mu.RLock()
	title := h.title
	desc := h.description
	h.mu.RUnlock()

	snapshots := h.engine.Snapshot()

	var (
		groupIndex = make(map[string]int)
		groups     []monitorGroup
		incidents  []incidentView
		activeCnt  int
		downCnt    int
		degCnt     int
	)

	for _, st := range snapshots {
		if !st.Monitor.Public {
			continue
		}

		statusStr := string(st.Status)
		paused := h.pauser != nil && h.pauser.IsPaused(st.Monitor.ID)
		if paused {
			statusStr = string(monitor.StatusPaused)
		} else {
			activeCnt++
			switch st.Status {
			case monitor.StatusDown:
				downCnt++
			case monitor.StatusDegraded:
				degCnt++
			}
		}

		uptimeStr := "100.00%"
		var daily []storage.DayStats
		if h.store != nil {
			if stats, err := h.store.Stats(r.Context(), st.Monitor.ID, from30d, now); err == nil {
				uptimeStr = fmt.Sprintf("%.2f%%", report.Uptime(stats))
			}
			if ds, err := h.store.DailyStats(r.Context(), st.Monitor.ID, from30d, now); err == nil {
				daily = ds
			}
		}

		groupName := st.Monitor.Group
		if groupName == "" {
			groupName = "Services"
		}
		idx, exists := groupIndex[groupName]
		if !exists {
			idx = len(groups)
			groupIndex[groupName] = idx
			groups = append(groups, monitorGroup{Name: groupName})
		}
		groups[idx].Monitors = append(groups[idx].Monitors, monitorItem{
			Name:      st.Monitor.Name,
			Status:    statusStr,
			Uptime30d: uptimeStr,
			Bars:      buildDayBars(now, daily),
		})

		if st.OpenIncident != nil {
			incidents = append(incidents, incidentView{
				ID:           st.OpenIncident.ID,
				MonitorName:  st.Monitor.Name,
				Cause:        st.OpenIncident.Cause,
				StartedAt:    st.OpenIncident.StartedAt.UTC().Format("2006-01-02 15:04 UTC"),
				Duration:     st.OpenIncident.Duration(now).Round(time.Second).String(),
				Acknowledged: st.OpenIncident.AcknowledgedAt != nil,
			})
		}
	}

	overallClass, overallBanner := bannerState(activeCnt, downCnt, degCnt)
	data := pageData{
		Title:         title,
		Description:   desc,
		OverallClass:  overallClass,
		OverallBanner: overallBanner,
		GeneratedAt:   now.Format("2006-01-02 15:04:05 UTC"),
		Groups:        groups,
		Incidents:     incidents,
	}

	var buf bytes.Buffer
	if err := statusTmpl.Execute(&buf, data); err != nil {
		http.Error(w, "failed to render status page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = buf.WriteTo(w)
}

func bannerState(active, down, degraded int) (string, string) {
	switch {
	case active > 0 && (down == active || down*2 >= active):
		return "major_outage", "Major outage"
	case down > 0:
		return "partial_outage", "Partial outage"
	case degraded > 0:
		return "degraded", "Degraded performance"
	default:
		return "operational", "All systems operational"
	}
}

func buildDayBars(now time.Time, daily []storage.DayStats) []dayBar {
	byDate := make(map[string]storage.DayStats, len(daily))
	for _, d := range daily {
		byDate[d.Day.UTC().Format("2006-01-02")] = d
	}

	todayUTC := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	bars := make([]dayBar, 0, 30)
	for offset := 29; offset >= 0; offset-- {
		day := todayUTC.AddDate(0, 0, -offset)
		key := day.Format("2006-01-02")
		d, ok := byDate[key]
		if !ok || d.Total == 0 {
			bars = append(bars, dayBar{
				State: "nodata",
				Title: fmt.Sprintf("%s: No data", key),
			})
			continue
		}
		switch {
		case d.Down > 0:
			bars = append(bars, dayBar{
				State: "down",
				Title: fmt.Sprintf("%s: Down (%d failed, %d up)", key, d.Down, d.Up),
			})
		case d.Degraded > 0:
			bars = append(bars, dayBar{
				State: "degraded",
				Title: fmt.Sprintf("%s: Degraded (%d degraded, %d up)", key, d.Degraded, d.Up),
			})
		default:
			bars = append(bars, dayBar{
				State: "up",
				Title: fmt.Sprintf("%s: Operational (%d checks)", key, d.Total),
			})
		}
	}
	return bars
}
