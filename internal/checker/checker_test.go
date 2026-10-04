package checker

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

func TestCheck_ReturnsSuccessForHealthyServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	target := monitor.Monitor{
		ID:     "test-server",
		Name:   "Test Server",
		Type:   monitor.TypeHTTP,
		Target: server.URL,
	}

	result := CheckTarget(target)
	if result.Status != monitor.StatusUp {
		t.Fatalf("expected status %s, got %s (%s)", monitor.StatusUp, result.Status, result.Message)
	}
	if result.StatusCode != http.StatusOK {
		t.Fatalf("expected %d got %d", http.StatusOK, result.StatusCode)
	}
}
