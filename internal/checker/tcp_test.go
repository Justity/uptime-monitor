package checker

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

func TestTCPChecker_OpenAndClosed(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	addr := ln.Addr().String()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	reg := NewRegistry()
	upRes := reg.Check(context.Background(), monitor.Monitor{
		ID:      "tcp-open",
		Type:    monitor.TypeTCP,
		Target:  addr,
		Timeout: 2 * time.Second,
	})
	if upRes.Status != monitor.StatusUp {
		t.Fatalf("expected status up for open listener, got %s (%s)", upRes.Status, upRes.Message)
	}

	_ = ln.Close()
	<-done

	downRes := reg.Check(context.Background(), monitor.Monitor{
		ID:      "tcp-closed",
		Type:    monitor.TypeTCP,
		Target:  addr,
		Timeout: 2 * time.Second,
	})
	if downRes.Status != monitor.StatusDown {
		t.Fatalf("expected status down for closed listener, got %s", downRes.Status)
	}
}
