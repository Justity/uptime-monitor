package checker

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

func TestHTTPChecker_Healthy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer server.Close()

	reg := NewRegistry()
	res := reg.Check(context.Background(), monitor.Monitor{
		ID:      "healthy",
		Type:    monitor.TypeHTTP,
		Target:  server.URL,
		Timeout: 2 * time.Second,
	})
	if res.Status != monitor.StatusUp {
		t.Fatalf("status = %s (%s), want up", res.Status, res.Message)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status_code = %d, want 200", res.StatusCode)
	}
}

func TestHTTPChecker_UnexpectedStatusAndBodyMatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Method != http.MethodPost || r.Header.Get("X-Token") != "abc" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if string(b) != "ping" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("pong-ready"))
	}))
	defer server.Close()

	reg := NewRegistry()

	failRes := reg.Check(context.Background(), monitor.Monitor{
		ID:      "fail",
		Type:    monitor.TypeHTTP,
		Target:  server.URL + "/fail",
		Timeout: 2 * time.Second,
	})
	if failRes.Status != monitor.StatusDown || failRes.Message != "unexpected status 503" {
		t.Fatalf("got status=%s msg=%q, want down / unexpected status 503", failRes.Status, failRes.Message)
	}

	okRes := reg.Check(context.Background(), monitor.Monitor{
		ID:      "post-ok",
		Type:    monitor.TypeHTTP,
		Target:  server.URL + "/ok",
		Timeout: 2 * time.Second,
		HTTP: &monitor.HTTPOptions{
			Method:         http.MethodPost,
			Headers:        map[string]string{"X-Token": "abc"},
			Body:           "ping",
			ExpectedStatus: []int{201},
			BodyContains:   "pong-ready",
		},
	})
	if okRes.Status != monitor.StatusUp || okRes.StatusCode != http.StatusCreated {
		t.Fatalf("got status=%s code=%d msg=%q, want up 201", okRes.Status, okRes.StatusCode, okRes.Message)
	}

	missBodyRes := reg.Check(context.Background(), monitor.Monitor{
		ID:      "miss-body",
		Type:    monitor.TypeHTTP,
		Target:  server.URL + "/ok",
		Timeout: 2 * time.Second,
		HTTP: &monitor.HTTPOptions{
			Method:         http.MethodPost,
			Headers:        map[string]string{"X-Token": "abc"},
			Body:           "ping",
			ExpectedStatus: []int{201},
			BodyContains:   "not-present",
		},
	})
	if missBodyRes.Status != monitor.StatusDown {
		t.Fatalf("expected down on missing body substring, got %s", missBodyRes.Status)
	}
}

func TestHTTPChecker_RedirectsAndLatencyAndTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redir":
			http.Redirect(w, r, "/final", http.StatusFound)
		case "/slow":
			time.Sleep(40 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	reg := NewRegistry()

	follow := reg.Check(context.Background(), monitor.Monitor{
		ID:      "redir-follow",
		Type:    monitor.TypeHTTP,
		Target:  server.URL + "/redir",
		Timeout: 2 * time.Second,
		HTTP:    &monitor.HTTPOptions{FollowRedirects: true, ExpectedStatus: []int{200}},
	})
	if follow.Status != monitor.StatusUp || follow.StatusCode != 200 {
		t.Fatalf("follow redirect = %+v", follow)
	}

	noFollow := reg.Check(context.Background(), monitor.Monitor{
		ID:      "redir-stop",
		Type:    monitor.TypeHTTP,
		Target:  server.URL + "/redir",
		Timeout: 2 * time.Second,
		HTTP:    &monitor.HTTPOptions{FollowRedirects: false, ExpectedStatus: []int{302}},
	})
	if noFollow.Status != monitor.StatusUp || noFollow.StatusCode != 302 {
		t.Fatalf("no-follow redirect = %+v", noFollow)
	}

	degraded := reg.Check(context.Background(), monitor.Monitor{
		ID:      "slow",
		Type:    monitor.TypeHTTP,
		Target:  server.URL + "/slow",
		Timeout: 2 * time.Second,
		HTTP:    &monitor.HTTPOptions{FollowRedirects: true, LatencyThreshold: 10 * time.Millisecond},
	})
	if degraded.Status != monitor.StatusDegraded {
		t.Fatalf("expected degraded on slow response, got %s (%s)", degraded.Status, degraded.Message)
	}

	timedOut := reg.Check(context.Background(), monitor.Monitor{
		ID:      "timeout",
		Type:    monitor.TypeHTTP,
		Target:  server.URL + "/slow",
		Timeout: 10 * time.Millisecond,
	})
	if timedOut.Status != monitor.StatusDown {
		t.Fatalf("expected down on timeout, got %s", timedOut.Status)
	}
}

func TestHTTPChecker_TLSAndCertWarning(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	reg := NewRegistry()

	strictFail := reg.Check(context.Background(), monitor.Monitor{
		ID:      "tls-strict",
		Type:    monitor.TypeHTTP,
		Target:  server.URL,
		Timeout: 2 * time.Second,
	})
	if strictFail.Status != monitor.StatusDown {
		t.Fatalf("expected down for untrusted cert without InsecureSkipVerify, got %s", strictFail.Status)
	}

	insecureOK := reg.Check(context.Background(), monitor.Monitor{
		ID:      "tls-insecure",
		Type:    monitor.TypeHTTP,
		Target:  server.URL,
		Timeout: 2 * time.Second,
		HTTP: &monitor.HTTPOptions{
			FollowRedirects:    true,
			InsecureSkipVerify: true,
			CertExpiryWarning:  1 * time.Hour,
		},
	})
	if insecureOK.Status != monitor.StatusUp || insecureOK.CertExpiresAt == nil {
		t.Fatalf("expected up with cert expiry recorded, got %+v", insecureOK)
	}

	warnWindow := time.Until(server.Certificate().NotAfter) + 48*time.Hour
	expiringSoon := reg.Check(context.Background(), monitor.Monitor{
		ID:      "tls-warn",
		Type:    monitor.TypeHTTP,
		Target:  server.URL,
		Timeout: 2 * time.Second,
		HTTP: &monitor.HTTPOptions{
			FollowRedirects:    true,
			InsecureSkipVerify: true,
			CertExpiryWarning:  warnWindow,
		},
	})
	if expiringSoon.Status != monitor.StatusDegraded || !strings.Contains(expiringSoon.Message, "certificate expires in") {
		t.Fatalf("expected degraded cert warning, got %+v", expiringSoon)
	}
}

func TestRegistry_UnknownType(t *testing.T) {
	reg := NewRegistry()
	res := reg.Check(context.Background(), monitor.Monitor{
		ID:   "bad",
		Type: monitor.Type("icmp"),
	})
	if res.Status != monitor.StatusDown || !strings.Contains(res.Message, "unsupported monitor type") {
		t.Fatalf("unexpected result: %+v", res)
	}
}
