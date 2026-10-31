package monitor

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

type Type string

const (
	TypeHTTP Type = "http"
	TypeTCP  Type = "tcp"
	TypeTLS  Type = "tls"
	TypeDNS  Type = "dns"
)

func (t Type) Valid() bool {
	switch t {
	case TypeHTTP, TypeTCP, TypeTLS, TypeDNS:
		return true
	default:
		return false
	}
}

type Status string

const (
	StatusUnknown  Status = "unknown"
	StatusUp       Status = "up"
	StatusDegraded Status = "degraded"
	StatusDown     Status = "down"
	StatusPaused   Status = "paused"
)

type Monitor struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Type              Type              `json:"type"`
	Target            string            `json:"target"`
	Interval          time.Duration     `json:"interval"`
	Timeout           time.Duration     `json:"timeout"`
	FailureThreshold  int               `json:"failure_threshold"`
	RecoveryThreshold int               `json:"recovery_threshold"`
	Group             string            `json:"group,omitempty"`
	Public            bool              `json:"public"`
	Tags              map[string]string `json:"tags,omitempty"`
	SLOTarget         float64           `json:"slo_target"`
	Notify            []string          `json:"notify,omitempty"`
	HTTP              *HTTPOptions      `json:"http,omitempty"`
	TLS               *TLSOptions       `json:"tls,omitempty"`
	DNS               *DNSOptions       `json:"dns,omitempty"`
}

type HTTPOptions struct {
	Method             string            `json:"method,omitempty"`
	Headers            map[string]string `json:"headers,omitempty"`
	Body               string            `json:"body,omitempty"`
	ExpectedStatus     []int             `json:"expected_status,omitempty"`
	BodyContains       string            `json:"body_contains,omitempty"`
	FollowRedirects    bool              `json:"follow_redirects"`
	InsecureSkipVerify bool              `json:"insecure_skip_verify,omitempty"`
	LatencyThreshold   time.Duration     `json:"latency_threshold,omitempty"`
	CertExpiryWarning  time.Duration     `json:"cert_expiry_warning,omitempty"`
}

type TLSOptions struct {
	ExpiryWarning time.Duration `json:"expiry_warning,omitempty"`
	ServerName    string        `json:"server_name,omitempty"`
}

type DNSOptions struct {
	RecordType string   `json:"record_type,omitempty"`
	Expected   []string `json:"expected,omitempty"`
	Resolver   string   `json:"resolver,omitempty"`
}

type Result struct {
	MonitorID     string        `json:"monitor_id"`
	Status        Status        `json:"status"`
	CheckedAt     time.Time     `json:"checked_at"`
	Latency       time.Duration `json:"latency"`
	StatusCode    int           `json:"status_code,omitempty"`
	Message       string        `json:"message,omitempty"`
	CertExpiresAt *time.Time    `json:"cert_expires_at,omitempty"`
}

func (r Result) String() string {
	return fmt.Sprintf("%s | %s | %d | %s | %s",
		r.MonitorID, r.Status, r.StatusCode, r.Latency.Round(time.Millisecond), r.Message)
}

type Incident struct {
	ID             string     `json:"id"`
	MonitorID      string     `json:"monitor_id"`
	StartedAt      time.Time  `json:"started_at"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	Cause          string     `json:"cause"`
	AcknowledgedAt *time.Time `json:"acknowledged_at,omitempty"`
	AcknowledgedBy string     `json:"acknowledged_by,omitempty"`
}

func (i Incident) Duration(now time.Time) time.Duration {
	end := now
	if i.ResolvedAt != nil {
		end = *i.ResolvedAt
	}
	if end.Before(i.StartedAt) {
		return 0
	}
	return end.Sub(i.StartedAt)
}

func NewIncidentID() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate incident id: %w", err)
	}
	return "inc_" + hex.EncodeToString(buf[:]), nil
}

type EventKind string

const (
	EventIncidentOpened   EventKind = "incident.opened"
	EventIncidentResolved EventKind = "incident.resolved"
	EventMonitorDegraded  EventKind = "monitor.degraded"
)

type Event struct {
	Kind       EventKind `json:"event"`
	Monitor    Monitor   `json:"monitor"`
	Incident   *Incident `json:"incident,omitempty"`
	Result     Result    `json:"result"`
	OccurredAt time.Time `json:"occurred_at"`
}
