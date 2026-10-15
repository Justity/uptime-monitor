package checker

import (
	"context"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

func TestMatchExpected(t *testing.T) {
	tests := []struct {
		name     string
		got      []string
		expected []string
		want     bool
	}{
		{
			name:     "empty expected accepts any record",
			got:      []string{"93.184.216.34"},
			expected: nil,
			want:     true,
		},
		{
			name:     "case insensitive and trailing dot trimmed",
			got:      []string{"EDGE.EXAMPLE.COM."},
			expected: []string{"other.example.com", "edge.example.com"},
			want:     true,
		},
		{
			name:     "mismatch",
			got:      []string{"1.2.3.4"},
			expected: []string{"5.6.7.8"},
			want:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchExpected(tc.got, tc.expected); got != tc.want {
				t.Fatalf("matchExpected(%v, %v) = %v, want %v", tc.got, tc.expected, got, tc.want)
			}
		})
	}
}

func TestDNSChecker_Localhost(t *testing.T) {
	reg := NewRegistry()

	upRes := reg.Check(context.Background(), monitor.Monitor{
		ID:      "dns-localhost-up",
		Type:    monitor.TypeDNS,
		Target:  "localhost",
		Timeout: 2 * time.Second,
		DNS: &monitor.DNSOptions{
			RecordType: "A",
			Expected:   []string{"127.0.0.1"},
		},
	})
	if upRes.Status != monitor.StatusUp {
		t.Fatalf("expected localhost A=127.0.0.1 to be up, got %s (%s)", upRes.Status, upRes.Message)
	}

	mismatchRes := reg.Check(context.Background(), monitor.Monitor{
		ID:      "dns-localhost-mismatch",
		Type:    monitor.TypeDNS,
		Target:  "localhost",
		Timeout: 2 * time.Second,
		DNS: &monitor.DNSOptions{
			RecordType: "A",
			Expected:   []string{"203.0.113.10"},
		},
	})
	if mismatchRes.Status != monitor.StatusDown {
		t.Fatalf("expected localhost mismatch to be down, got %s", mismatchRes.Status)
	}

	badType := reg.Check(context.Background(), monitor.Monitor{
		ID:      "dns-bad-type",
		Type:    monitor.TypeDNS,
		Target:  "localhost",
		Timeout: 2 * time.Second,
		DNS: &monitor.DNSOptions{
			RecordType: "SRV",
		},
	})
	if badType.Status != monitor.StatusDown {
		t.Fatalf("expected unsupported type to be down, got %s", badType.Status)
	}
}
