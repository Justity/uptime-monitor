package metrics

import (
	"net/http"

	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Metrics struct {
	reg           *prometheus.Registry
	checksTotal   *prometheus.CounterVec
	checkDuration *prometheus.HistogramVec
	monitorUp     *prometheus.GaugeVec
	tlsCertExpiry *prometheus.GaugeVec
	openIncidents prometheus.Gauge
	notifications *prometheus.CounterVec
	buildInfo     *prometheus.GaugeVec
}

func New(ver, commit string) *Metrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	m := &Metrics{
		reg: reg,
		checksTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "uptime_monitor_checks_total",
			Help: "Total number of monitor checks executed.",
		}, []string{"monitor", "type", "status"}),
		checkDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "uptime_monitor_check_duration_seconds",
			Help:    "Duration of monitor probes in seconds.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
		}, []string{"monitor", "type"}),
		monitorUp: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "uptime_monitor_up",
			Help: "Current availability status of each monitor (1 = up or degraded, 0 = down).",
		}, []string{"monitor", "type"}),
		tlsCertExpiry: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "uptime_monitor_tls_cert_expiry_timestamp_seconds",
			Help: "Unix timestamp in seconds when the monitor's TLS leaf certificate expires.",
		}, []string{"monitor"}),
		openIncidents: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "uptime_monitor_open_incidents",
			Help: "Current number of active open outage incidents.",
		}),
		notifications: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "uptime_monitor_notifications_total",
			Help: "Total number of notification delivery attempts grouped by channel and result.",
		}, []string{"channel", "result"}),
		buildInfo: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "uptime_monitor_build_info",
			Help: "Build metadata for Uptime Guard (always 1).",
		}, []string{"version", "commit"}),
	}

	reg.MustRegister(
		m.checksTotal,
		m.checkDuration,
		m.monitorUp,
		m.tlsCertExpiry,
		m.openIncidents,
		m.notifications,
		m.buildInfo,
	)

	m.buildInfo.WithLabelValues(ver, commit).Set(1)
	return m
}

func (m *Metrics) Registry() *prometheus.Registry {
	return m.reg
}

func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{Registry: m.reg})
}

func (m *Metrics) RecordCheck(mon monitor.Monitor, res monitor.Result) {
	monType := string(mon.Type)
	m.checksTotal.WithLabelValues(mon.ID, monType, string(res.Status)).Inc()
	m.checkDuration.WithLabelValues(mon.ID, monType).Observe(res.Latency.Seconds())

	upVal := 0.0
	if res.Status == monitor.StatusUp || res.Status == monitor.StatusDegraded {
		upVal = 1.0
	}
	m.monitorUp.WithLabelValues(mon.ID, monType).Set(upVal)

	if res.CertExpiresAt != nil {
		m.tlsCertExpiry.WithLabelValues(mon.ID).Set(float64(res.CertExpiresAt.UTC().Unix()))
	}
}

func (m *Metrics) SetOpenIncidents(count int) {
	m.openIncidents.Set(float64(count))
}

func (m *Metrics) RecordNotification(channel, result string) {
	m.notifications.WithLabelValues(channel, result).Inc()
}
