package worker

import (
    "context"
    "log/slog"
    "time"

    "github.com/ronaldo/notification-svc/internal/engine"
    "github.com/ronaldo/notification-svc/internal/repository"
)

type Worker struct {
    engine     *engine.Engine
    outboxRepo repository.OutboxRepository
    interval   time.Duration
    batchSize  int
    stopCh     chan struct{}
}

func New(
    engine *engine.Engine,
    outboxRepo repository.OutboxRepository,
    opts ...Option,
) *Worker {
    w := &Worker{
        engine:     engine,
        outboxRepo: outboxRepo,
        interval:   15 * time.Second,
        batchSize:  50,
        stopCh:     make(chan struct{}),
    }
    for _, opt := range opts {
        opt(w)
    }
    return w
}

type Option func(*Worker)

func WithInterval(d time.Duration) Option {
    return func(w *Worker) {
        w.interval = d
    }
}

func WithBatchSize(n int) Option {
    return func(w *Worker) {
        w.batchSize = n
    }
}

func (w *Worker) Start(ctx context.Context) {
    slog.Info("worker started", "interval", w.interval, "batch_size", w.batchSize)
    ticker := time.NewTicker(w.interval)
    defer ticker.Stop()

    for {
        select {
        case <-ctx.Done():
            slog.Info("worker stopped")
            return
        case <-ticker.C:
            w.processBatch(ctx)
        }
    }
}

func (w *Worker) processBatch(ctx context.Context) {
    now := time.Now()
    outboxes, err := w.outboxRepo.FetchForRetry(ctx, w.batchSize, now)
    if err != nil {
        slog.ErrorContext(ctx, "worker fetch failed", "error", err)
        return
    }

    if len(outboxes) == 0 {
        return
    }

    log := slog.With("batch_size", len(outboxes))
    log.InfoContext(ctx, "worker processing outbox batch")

    for _, ob := range outboxes {
        if err := w.engine.RetryOutbox(ctx, ob); err != nil {
            log.ErrorContext(ctx, "retry failed for outbox",
                "outbox_id", ob.ID,
                "error", err,
            )
        }
    }
}
