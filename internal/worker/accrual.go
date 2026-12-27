// Package worker implements background asynchronous processing jobs,
// including polling the external accrual system for pending orders.
package worker

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"github.com/astre-ash/gophermart/internal/clients/accrual"
	"github.com/astre-ash/gophermart/internal/domain"
)

const (
	defaultPollInterval  = 1 * time.Second
	defaultBatchLimit    = 50
	defaultWorkerCount   = 5
	defaultMaxRetryDelay = 60 * time.Second
)

// ErrNilDependency is returned when a required worker dependency is nil.
var ErrNilDependency = errors.New("worker dependency cannot be nil")

// OrderStore defines order persistence operations required by AccrualWorker.
type OrderStore interface {
	GetPendingOrders(ctx context.Context, limit int) ([]domain.Order, error)
	UpdateOrderAccrual(ctx context.Context, number string, status domain.OrderStatus, accrual *decimal.Decimal) error
	ScheduleOrderRetry(ctx context.Context, number string, baseDelay, maxDelay time.Duration) error
}

// AccrualClient queries the external accrual system for order calculation results.
type AccrualClient interface {
	GetOrderAccrual(ctx context.Context, orderNumber string) (accrual.OrderAccrual, error)
}

// Config configures the polling cadence and concurrency of AccrualWorker.
type Config struct {
	PollInterval time.Duration
	BatchLimit   int
	Workers      int
}

// AccrualWorker polls pending orders and synchronizes their accrual status in the background.
type AccrualWorker struct {
	orders       OrderStore
	client       AccrualClient
	log          *slog.Logger
	pollInterval time.Duration
	batchLimit   int
	workers      int
}

// NewAccrualWorker constructs an AccrualWorker with the given dependencies and configuration.
func NewAccrualWorker(
	orders OrderStore,
	client AccrualClient,
	log *slog.Logger,
	cfg Config,
) (*AccrualWorker, error) {
	if orders == nil || client == nil {
		return nil, ErrNilDependency
	}

	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}

	if cfg.PollInterval <= 0 {
		cfg.PollInterval = defaultPollInterval
	}

	if cfg.BatchLimit <= 0 {
		cfg.BatchLimit = defaultBatchLimit
	}

	if cfg.Workers <= 0 {
		cfg.Workers = defaultWorkerCount
	}

	return &AccrualWorker{
		orders:       orders,
		client:       client,
		log:          log,
		pollInterval: cfg.PollInterval,
		batchLimit:   cfg.BatchLimit,
		workers:      cfg.Workers,
	}, nil
}

// Run continuously polls pending orders until ctx is canceled.
func (w *AccrualWorker) Run(ctx context.Context) error {
	w.log.Info("accrual worker started",
		slog.Duration("poll_interval", w.pollInterval),
		slog.Int("workers", w.workers),
	)

	for {
		select {
		case <-ctx.Done():
			w.log.Info("accrual worker stopped")
			return nil
		default:
		}

		retryAfter, err := w.ProcessOnce(ctx)
		if err != nil && !errors.Is(err, context.Canceled) {
			w.log.ErrorContext(ctx, "accrual poll cycle failed", slog.Any("error", err))
		}

		wait := w.pollInterval
		if retryAfter > 0 {
			wait = retryAfter
			w.log.WarnContext(ctx, "accrual worker paused due to rate limit", slog.Duration("retry_after", wait))
		}

		if !sleepWithContext(ctx, wait) {
			w.log.Info("accrual worker stopped")
			return nil
		}
	}
}

// ProcessOnce fetches one batch of pending orders and queries the accrual service concurrently.
// If the accrual service responds with HTTP 429, it stops dispatching further requests in the
// current batch and returns the requested Retry-After duration.
func (w *AccrualWorker) ProcessOnce(ctx context.Context) (time.Duration, error) {
	orders, err := w.orders.GetPendingOrders(ctx, w.batchLimit)
	if err != nil {
		return 0, err
	}
	if len(orders) == 0 {
		return 0, nil
	}

	jobs := make(chan domain.Order, len(orders))
	for _, o := range orders {
		jobs <- o
	}
	close(jobs)

	batchCtx, cancelBatch := context.WithCancel(ctx)
	defer cancelBatch()

	var (
		mu         sync.Mutex
		retryAfter time.Duration
	)

	workerCount := min(w.workers, len(orders))
	var wg sync.WaitGroup
	for range workerCount {
		wg.Go(func() {
			for o := range jobs {
				if batchCtx.Err() != nil {
					return
				}

				delay := w.processOrder(ctx, batchCtx, o)
				if delay > 0 {
					mu.Lock()
					if delay > retryAfter {
						retryAfter = delay
					}
					mu.Unlock()
					cancelBatch()
					return
				}
			}
		})
	}

	wg.Wait()
	return retryAfter, nil
}

func (w *AccrualWorker) processOrder(appCtx, batchCtx context.Context, order domain.Order) time.Duration {
	res, err := w.client.GetOrderAccrual(batchCtx, order.Number)
	if err != nil {
		if errors.Is(err, accrual.ErrOrderNotRegistered) {
			w.log.DebugContext(appCtx, "order not yet registered in accrual system", slog.String("order", order.Number))
			w.scheduleRetry(appCtx, order.Number)
			return 0
		}

		if rlErr, ok := errors.AsType[*accrual.RateLimitError](err); ok {
			return rlErr.RetryAfter
		}

		if errors.Is(err, context.Canceled) && batchCtx.Err() != nil {
			return 0
		}

		w.log.WarnContext(appCtx, "failed to fetch accrual for order",
			slog.String("order", order.Number),
			slog.Any("error", err),
		)
		w.scheduleRetry(appCtx, order.Number)
		return 0
	}

	if err := w.orders.UpdateOrderAccrual(appCtx, order.Number, res.Status, res.Accrual); err != nil {
		w.log.ErrorContext(appCtx, "failed to persist order accrual update",
			slog.String("order", order.Number),
			slog.Any("error", err),
		)
	}

	return 0
}

func (w *AccrualWorker) scheduleRetry(ctx context.Context, orderNumber string) {
	if ctx.Err() != nil {
		return
	}

	baseDelay := w.pollInterval * 2
	maxDelay := max(defaultMaxRetryDelay, baseDelay)

	if err := w.orders.ScheduleOrderRetry(ctx, orderNumber, baseDelay, maxDelay); err != nil && !errors.Is(err, context.Canceled) {
		w.log.WarnContext(ctx, "failed to schedule order retry backoff",
			slog.String("order", orderNumber),
			slog.Any("error", err),
		)
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false

	case <-timer.C:
		return true
	}
}
