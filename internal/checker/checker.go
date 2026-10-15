package checker

import (
	"context"
	"fmt"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

type Checker interface {
	Check(ctx context.Context, m monitor.Monitor) monitor.Result
}

type Registry struct {
	checkers map[monitor.Type]Checker
}

func NewRegistry() *Registry {
	r := &Registry{
		checkers: make(map[monitor.Type]Checker),
	}
	r.Register(monitor.TypeHTTP, NewHTTPChecker())
	r.Register(monitor.TypeTCP, NewTCPChecker())
	r.Register(monitor.TypeTLS, NewTLSChecker())
	r.Register(monitor.TypeDNS, NewDNSChecker())
	return r
}

func (r *Registry) Register(t monitor.Type, c Checker) {
	r.checkers[t] = c
}

func (r *Registry) Check(ctx context.Context, m monitor.Monitor) monitor.Result {
	c, ok := r.checkers[m.Type]
	if !ok {
		return monitor.Result{
			MonitorID: m.ID,
			Status:    monitor.StatusDown,
			CheckedAt: time.Now().UTC(),
			Message:   fmt.Sprintf("unsupported monitor type %q", m.Type),
		}
	}

	checkCtx := ctx
	var cancel context.CancelFunc
	if m.Timeout > 0 {
		checkCtx, cancel = context.WithTimeout(ctx, m.Timeout)
		defer cancel()
	}

	res := c.Check(checkCtx, m)
	res.MonitorID = m.ID
	if res.CheckedAt.IsZero() {
		res.CheckedAt = time.Now().UTC()
	}
	return res
}
