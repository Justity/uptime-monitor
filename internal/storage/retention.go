package storage

import (
	"context"
	"log/slog"
	"time"
)

type ResultPruner interface {
	DeleteResultsBefore(ctx context.Context, t time.Time) (int64, error)
}

func PruneResults(ctx context.Context, pruner ResultPruner, retention time.Duration, now time.Time) (int64, error) {
	if retention <= 0 {
		return 0, nil
	}
	cutoff := now.UTC().Add(-retention)
	return pruner.DeleteResultsBefore(ctx, cutoff)
}

func RunRetentionLoop(ctx context.Context, pruner ResultPruner, retention, interval time.Duration, logger *slog.Logger) {
	if retention <= 0 || interval <= 0 {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	pruneOnce := func() {
		deleted, err := PruneResults(ctx, pruner, retention, time.Now().UTC())
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.Warn("failed to prune expired check results", "error", err)
			return
		}
		if deleted > 0 {
			logger.Info("pruned expired check results", "deleted", deleted, "retention", retention.String())
		}
	}

	pruneOnce()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pruneOnce()
		}
	}
}
