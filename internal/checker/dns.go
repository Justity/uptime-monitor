package checker

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

type DNSChecker struct {
	now func() time.Time
}

func NewDNSChecker() *DNSChecker {
	return &DNSChecker{
		now: func() time.Time { return time.Now().UTC() },
	}
}

func (c *DNSChecker) Check(ctx context.Context, m monitor.Monitor) monitor.Result {
	recType := "A"
	var expected []string
	var customResolver string

	if m.DNS != nil {
		if m.DNS.RecordType != "" {
			recType = strings.ToUpper(m.DNS.RecordType)
		}
		expected = m.DNS.Expected
		customResolver = m.DNS.Resolver
	}

	resolver := net.DefaultResolver
	if customResolver != "" {
		resolver = &net.Resolver{
			PreferGo: true,
			Dial: func(dialCtx context.Context, network, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(dialCtx, network, customResolver)
			},
		}
	}

	start := time.Now()
	got, err := lookupRecords(ctx, resolver, m.Target, recType)
	latency := time.Since(start)
	now := c.now()

	if err != nil {
		return monitor.Result{
			MonitorID: m.ID,
			Status:    monitor.StatusDown,
			CheckedAt: now,
			Latency:   latency,
			Message:   err.Error(),
		}
	}

	if len(got) == 0 {
		return monitor.Result{
			MonitorID: m.ID,
			Status:    monitor.StatusDown,
			CheckedAt: now,
			Latency:   latency,
			Message:   fmt.Sprintf("no %s records found for %s", recType, m.Target),
		}
	}

	if !matchExpected(got, expected) {
		return monitor.Result{
			MonitorID: m.ID,
			Status:    monitor.StatusDown,
			CheckedAt: now,
			Latency:   latency,
			Message:   fmt.Sprintf("dns mismatch for %s (%s): got %v", m.Target, recType, got),
		}
	}

	return monitor.Result{
		MonitorID: m.ID,
		Status:    monitor.StatusUp,
		CheckedAt: now,
		Latency:   latency,
		Message:   fmt.Sprintf("resolved %d %s record(s)", len(got), recType),
	}
}

func lookupRecords(ctx context.Context, resolver *net.Resolver, target, recType string) ([]string, error) {
	switch recType {
	case "A":
		ips, err := resolver.LookupIP(ctx, "ip4", target)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(ips))
		for _, ip := range ips {
			out = append(out, ip.String())
		}
		return out, nil
	case "AAAA":
		ips, err := resolver.LookupIP(ctx, "ip6", target)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(ips))
		for _, ip := range ips {
			out = append(out, ip.String())
		}
		return out, nil
	case "CNAME":
		cname, err := resolver.LookupCNAME(ctx, target)
		if err != nil {
			return nil, err
		}
		if cname == "" {
			return nil, nil
		}
		return []string{cname}, nil
	case "MX":
		mxs, err := resolver.LookupMX(ctx, target)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(mxs))
		for _, mx := range mxs {
			out = append(out, mx.Host)
		}
		return out, nil
	case "TXT":
		return resolver.LookupTXT(ctx, target)
	default:
		return nil, fmt.Errorf("unsupported dns record type %q", recType)
	}
}

func matchExpected(got, expected []string) bool {
	if len(expected) == 0 {
		return true
	}
	wantSet := make(map[string]struct{}, len(expected))
	for _, e := range expected {
		wantSet[normalizeDNSValue(e)] = struct{}{}
	}
	for _, g := range got {
		if _, ok := wantSet[normalizeDNSValue(g)]; ok {
			return true
		}
	}
	return false
}

func normalizeDNSValue(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
}
