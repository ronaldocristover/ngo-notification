package worker

import (
    "context"
    "log/slog"
    "sync"
    "time"

    "github.com/google/uuid"
    "ngo-notification/internal/engine"
    "ngo-notification/internal/repository"
)

type Worker struct {
    engine      *engine.Engine
    outboxRepo  repository.OutboxRepository
    interval    time.Duration
    batchSize   int
    lease       time.Duration
    concurrency int
    workerID    string
    stopCh      chan struct{}
}

func New(
    engine *engine.Engine,
    outboxRepo repository.OutboxRepository,
    opts ...Option,
) *Worker {
    w := &Worker{
        engine:      engine,
        outboxRepo:  outboxRepo,
        interval:    15 * time.Second,
        batchSize:   50,
        lease:       5 * time.Minute,
        concurrency: 4,
        workerID:    uuid.NewString(),
        stopCh:      make(chan struct{}),
    }
    for _, opt := range opts {
        opt(w)
    }
    if w.concurrency < 1 {
        w.concurrency = 1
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

func WithLease(d time.Duration) Option {
    return func(w *Worker) {
        w.lease = d
    }
}

func WithConcurrency(n int) Option {
    return func(w *Worker) {
        w.concurrency = n
    }
}

func (w *Worker) Start(ctx context.Context) {
    slog.Info("worker started",
        "interval", w.interval,
        "batch_size", w.batchSize,
        "concurrency", w.concurrency,
    )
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
    outboxes, err := w.outboxRepo.ClaimForRetry(ctx, w.workerID, w.batchSize, now, w.lease)
    if err != nil {
        slog.ErrorContext(ctx, "worker claim failed", "error", err)
        return
    }

    if len(outboxes) == 0 {
        return
    }

    log := slog.With("batch_size", len(outboxes))
    log.InfoContext(ctx, "worker processing outbox batch")

    sem := make(chan struct{}, w.concurrency)
    var wg sync.WaitGroup
    for _, ob := range outboxes {
        ob := ob
        wg.Add(1)
        sem <- struct{}{}
        go func() {
            defer wg.Done()
            defer func() { <-sem }()
            if err := w.engine.RetryOutbox(ctx, ob); err != nil {
                log.ErrorContext(ctx, "retry failed for outbox",
                    "outbox_id", ob.ID,
                    "error", err,
                )
            }
        }()
    }
    wg.Wait()
}
