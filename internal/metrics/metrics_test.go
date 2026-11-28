package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestMetrics_CollectorsAndHandler(t *testing.T) {
	m := New("v0.6.0", "abc1234")

	if got := testutil.ToFloat64(m.buildInfo.WithLabelValues("v0.6.0", "abc1234")); got != 1 {
		t.Fatalf("build_info = %v, want 1", got)
	}

	certExp := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	httpMon := monitor.Monitor{ID: "api", Type: monitor.TypeHTTP}

	m.RecordCheck(httpMon, monitor.Result{
		Status:        monitor.StatusUp,
		Latency:       120 * time.Millisecond,
		CertExpiresAt: &certExp,
	})
	if got := testutil.ToFloat64(m.checksTotal.WithLabelValues("api", "http", "up")); got != 1 {
		t.Fatalf("checks_total(up) = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.monitorUp.WithLabelValues("api", "http")); got != 1 {
		t.Fatalf("monitor_up = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.tlsCertExpiry.WithLabelValues("api")); got != float64(certExp.Unix()) {
		t.Fatalf("tls_cert_expiry = %v, want %v", got, certExp.Unix())
	}

	m.RecordCheck(httpMon, monitor.Result{
		Status:  monitor.StatusDegraded,
		Latency: 800 * time.Millisecond,
	})
	if got := testutil.ToFloat64(m.monitorUp.WithLabelValues("api", "http")); got != 1 {
		t.Fatalf("degraded monitor should remain monitor_up=1, got %v", got)
	}

	m.RecordCheck(httpMon, monitor.Result{
		Status:  monitor.StatusDown,
		Latency: 50 * time.Millisecond,
	})
	if got := testutil.ToFloat64(m.monitorUp.WithLabelValues("api", "http")); got != 0 {
		t.Fatalf("down monitor should have monitor_up=0, got %v", got)
	}

	m.SetOpenIncidents(2)
	if got := testutil.ToFloat64(m.openIncidents); got != 2 {
		t.Fatalf("open_incidents = %v, want 2", got)
	}

	m.RecordNotification("slack", "sent")
	m.RecordNotification("slack", "error")
	if got := testutil.ToFloat64(m.notifications.WithLabelValues("slack", "error")); got != 1 {
		t.Fatalf("notifications error = %v, want 1", got)
	}

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"uptime_monitor_checks_total",
		"uptime_monitor_check_duration_seconds",
		"uptime_monitor_up",
		"uptime_monitor_tls_cert_expiry_timestamp_seconds",
		"uptime_monitor_open_incidents",
		"uptime_monitor_notifications_total",
		"uptime_monitor_build_info",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics output missing %s", want)
		}
	}
}
