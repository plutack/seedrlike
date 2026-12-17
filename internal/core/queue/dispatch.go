package queue

import (
	"context"
	"log/slog"
	"time"

	framework "go.laravel.com/queue"
)

// DispatchPending bridges the durable domain records to Laravel. Only the
// worker executes stages. If publishing fails, the domain record stays pending.
func (q *DownloadQueue) DispatchPending(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := q.Publish(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("download_dispatch_retry", "reason", "laravel_queue_unavailable")
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		case <-q.wakeDispatch:
		}
	}
}

// Publish sends one batch of unpublished records to Laravel's database queue.
func (q *DownloadQueue) Publish(ctx context.Context) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, task := range q.tasks {
		if task.dispatched || task.running {
			continue
		}
		attempt, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, err := framework.From(attempt).Connection(Connection).OnQueue(Lane).Dispatch(attempt, ProcessDownload{ID: task.job.ID})
		cancel()
		if err != nil {
			return err
		}
		task.dispatched = true
	}
	return nil
}
