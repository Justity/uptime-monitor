package notify

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const (
	defaultQueueSize    = 1024
	defaultAttempts     = 3
	defaultBaseBackoff  = time.Second
	defaultDrainTimeout = 5 * time.Second
)

type Metrics interface {
	RecordNotification(channel, result string)
}

type DispatcherOptions struct {
	QueueSize    int
	Attempts     int
	BaseBackoff  time.Duration
	DrainTimeout time.Duration
}

type Dispatcher struct {
	notifiers map[string]Notifier
	defaults  []string
	metrics   Metrics
	logger    *slog.Logger
	opts      DispatcherOptions

	mu    sync.RWMutex
	maint *Maintenance
	queue chan Event
}

func NewDispatcher(
	notifiers map[string]Notifier,
	defaults []string,
	maint *Maintenance,
	metrics Metrics,
	logger *slog.Logger,
	opts DispatcherOptions,
) *Dispatcher {
	if opts.QueueSize <= 0 {
		opts.QueueSize = defaultQueueSize
	}
	if opts.Attempts <= 0 {
		opts.Attempts = defaultAttempts
	}
	if opts.BaseBackoff <= 0 {
		opts.BaseBackoff = defaultBaseBackoff
	}
	if opts.DrainTimeout <= 0 {
		opts.DrainTimeout = defaultDrainTimeout
	}
	if logger == nil {
		logger = slog.Default()
	}

	copiedNotifiers := make(map[string]Notifier, len(notifiers))
	for k, v := range notifiers {
		copiedNotifiers[k] = v
	}

	return &Dispatcher{
		notifiers: copiedNotifiers,
		defaults:  append([]string(nil), defaults...),
		maint:     maint,
		metrics:   metrics,
		logger:    logger,
		opts:      opts,
		queue:     make(chan Event, opts.QueueSize),
	}
}

func (d *Dispatcher) SetMaintenance(maint *Maintenance) {
	d.mu.Lock()
	d.maint = maint
	d.mu.Unlock()
}

func (d *Dispatcher) Publish(e Event) {
	channels := d.resolveChannels(e)
	if len(channels) == 0 {
		return
	}

	select {
	case d.queue <- e:
	default:
		d.logger.Warn("notification queue full, dropping event",
			"event", e.Kind,
			"monitor", e.Monitor.ID,
		)
		if d.metrics != nil {
			for _, ch := range channels {
				d.metrics.RecordNotification(ch, "dropped")
			}
		}
	}
}

func (d *Dispatcher) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			d.drainRemaining()
			return
		case e := <-d.queue:
			d.deliver(ctx, e)
		}
	}
}

func (d *Dispatcher) drainRemaining() {
	drainCtx, cancel := context.WithTimeout(context.Background(), d.opts.DrainTimeout)
	defer cancel()

	for {
		select {
		case e := <-d.queue:
			if drainCtx.Err() != nil {
				return
			}
			d.deliver(drainCtx, e)
		default:
			return
		}
	}
}

func (d *Dispatcher) deliver(ctx context.Context, e Event) {
	at := e.OccurredAt
	if at.IsZero() {
		at = time.Now().UTC()
	}

	d.mu.RLock()
	maint := d.maint
	d.mu.RUnlock()

	if maint != nil && maint.Active(e.Monitor.ID, at) {
		d.logger.Info("suppressing notification during maintenance window",
			"event", e.Kind,
			"monitor", e.Monitor.ID,
		)
		if d.metrics != nil {
			for _, ch := range d.resolveChannels(e) {
				d.metrics.RecordNotification(ch, "suppressed")
			}
		}
		return
	}

	for _, name := range d.resolveChannels(e) {
		n, ok := d.notifiers[name]
		if !ok {
			d.logger.Warn("notification channel not found", "channel", name, "monitor", e.Monitor.ID)
			continue
		}
		d.deliverWithRetry(ctx, name, n, e)
	}
}

func (d *Dispatcher) deliverWithRetry(ctx context.Context, channel string, n Notifier, e Event) {
	var lastErr error
	for attempt := 0; attempt < d.opts.Attempts; attempt++ {
		if attempt > 0 {
			backoff := d.opts.BaseBackoff << (attempt - 1)
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				if d.metrics != nil {
					d.metrics.RecordNotification(channel, "error")
				}
				return
			case <-timer.C:
			}
		}

		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := n.Notify(reqCtx, e)
		cancel()
		if err == nil {
			if d.metrics != nil {
				d.metrics.RecordNotification(channel, "sent")
			}
			return
		}
		lastErr = err
	}

	d.logger.Error("notification delivery failed",
		"channel", channel,
		"event", e.Kind,
		"monitor", e.Monitor.ID,
		"attempts", d.opts.Attempts,
		"error", lastErr,
	)
	if d.metrics != nil {
		d.metrics.RecordNotification(channel, "error")
	}
}

func (d *Dispatcher) resolveChannels(e Event) []string {
	if len(e.Monitor.Notify) > 0 {
		return e.Monitor.Notify
	}
	return d.defaults
}
