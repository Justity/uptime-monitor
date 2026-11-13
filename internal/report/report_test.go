package report

import (
	"math"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/storage"
)

func TestUptime(t *testing.T) {
	tests := []struct {
		name  string
		stats storage.Stats
		want  float64
	}{
		{
			name:  "no data defaults to 100%",
			stats: storage.Stats{},
			want:  100.0,
		},
		{
			name:  "degraded counts as available",
			stats: storage.Stats{Total: 100, Up: 80, Degraded: 15, Down: 5},
			want:  95.0,
		},
		{
			name:  "all down",
			stats: storage.Stats{Total: 10, Down: 10},
			want:  0.0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Uptime(tc.stats)
			if math.Abs(got-tc.want) > 1e-9 {
				t.Fatalf("Uptime() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestComputeErrorBudget(t *testing.T) {
	thirtyDays := 30 * 24 * time.Hour

	tests := []struct {
		name          string
		slo           float64
		uptime        float64
		window        time.Duration
		wantAllowed   time.Duration
		wantConsumed  time.Duration
		wantRemaining float64
	}{
		{
			name:          "half budget consumed on 99.9 SLO",
			slo:           99.9,
			uptime:        99.95,
			window:        thirtyDays,
			wantAllowed:   43*time.Minute + 12*time.Second,
			wantConsumed:  21*time.Minute + 36*time.Second,
			wantRemaining: 50.0,
		},
		{
			name:          "budget exhausted and overspent",
			slo:           99.9,
			uptime:        99.8,
			window:        thirtyDays,
			wantAllowed:   43*time.Minute + 12*time.Second,
			wantConsumed:  86*time.Minute + 24*time.Second,
			wantRemaining: -100.0,
		},
		{
			name:          "100 percent SLO met",
			slo:           100.0,
			uptime:        100.0,
			window:        24 * time.Hour,
			wantAllowed:   0,
			wantConsumed:  0,
			wantRemaining: 100.0,
		},
		{
			name:          "100 percent SLO violated",
			slo:           100.0,
			uptime:        99.0,
			window:        24 * time.Hour,
			wantAllowed:   0,
			wantConsumed:  14*time.Minute + 24*time.Second,
			wantRemaining: -100.0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeErrorBudget(tc.slo, tc.uptime, tc.window)
			if got.AllowedDowntime != tc.wantAllowed || got.ConsumedDowntime != tc.wantConsumed {
				t.Fatalf("got allowed=%v consumed=%v, want allowed=%v consumed=%v",
					got.AllowedDowntime, got.ConsumedDowntime, tc.wantAllowed, tc.wantConsumed)
			}
			if math.Abs(got.RemainingPercent-tc.wantRemaining) > 0.01 {
				t.Fatalf("remaining = %v, want %v", got.RemainingPercent, tc.wantRemaining)
			}
		})
	}
}
