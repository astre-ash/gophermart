package worker_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/clients/accrual"
	"github.com/astre-ash/gophermart/internal/domain"
	"github.com/astre-ash/gophermart/internal/worker"
)

type stubOrderStore struct {
	getPendingFn    func(ctx context.Context, limit int) ([]domain.Order, error)
	updateFn        func(ctx context.Context, number string, status domain.OrderStatus, accrual *decimal.Decimal) error
	scheduleRetryFn func(ctx context.Context, number string, baseDelay, maxDelay time.Duration) error
}

func (s *stubOrderStore) GetPendingOrders(ctx context.Context, limit int) ([]domain.Order, error) {
	return s.getPendingFn(ctx, limit)
}

func (s *stubOrderStore) UpdateOrderAccrual(ctx context.Context, number string, status domain.OrderStatus, accrual *decimal.Decimal) error {
	return s.updateFn(ctx, number, status, accrual)
}

func (s *stubOrderStore) ScheduleOrderRetry(ctx context.Context, number string, baseDelay, maxDelay time.Duration) error {
	if s.scheduleRetryFn == nil {
		return nil
	}
	return s.scheduleRetryFn(ctx, number, baseDelay, maxDelay)
}

type stubAccrualClient struct {
	getFn func(ctx context.Context, orderNumber string) (accrual.OrderAccrual, error)
}

func (s *stubAccrualClient) GetOrderAccrual(ctx context.Context, orderNumber string) (accrual.OrderAccrual, error) {
	return s.getFn(ctx, orderNumber)
}

func TestNewAccrualWorker_NilDeps(t *testing.T) {
	t.Parallel()

	_, err := worker.NewAccrualWorker(nil, &stubAccrualClient{}, nil, worker.Config{})
	require.ErrorIs(t, err, worker.ErrNilDependency)

	_, err = worker.NewAccrualWorker(&stubOrderStore{}, nil, nil, worker.Config{})
	require.ErrorIs(t, err, worker.ErrNilDependency)
}

func TestAccrualWorker_ProcessOnce_UpdatesAndDefersUnregistered(t *testing.T) {
	t.Parallel()

	var (
		mu       sync.Mutex
		updated  = make(map[string]domain.OrderStatus)
		deferred = make(map[string]time.Duration)
	)

	accrualAmount := decimal.RequireFromString("500.5")

	store := &stubOrderStore{
		getPendingFn: func(ctx context.Context, limit int) ([]domain.Order, error) {
			return []domain.Order{
				{Number: "12345678903", Status: domain.OrderStatusNew},
				{Number: "9278923470", Status: domain.OrderStatusProcessing},
				{Number: "2377225624", Status: domain.OrderStatusNew},
			}, nil
		},
		updateFn: func(ctx context.Context, number string, status domain.OrderStatus, val *decimal.Decimal) error {
			mu.Lock()
			defer mu.Unlock()
			updated[number] = status
			if number == "12345678903" {
				require.NotNil(t, val)
				assert.Equal(t, "500.5", val.String())
			}
			return nil
		},
		scheduleRetryFn: func(ctx context.Context, number string, baseDelay, maxDelay time.Duration) error {
			mu.Lock()
			defer mu.Unlock()
			deferred[number] = baseDelay
			assert.Equal(t, 60*time.Second, maxDelay)
			return nil
		},
	}

	client := &stubAccrualClient{
		getFn: func(ctx context.Context, orderNumber string) (accrual.OrderAccrual, error) {
			switch orderNumber {
			case "12345678903":
				return accrual.OrderAccrual{
					Order:   orderNumber,
					Status:  domain.OrderStatusProcessed,
					Accrual: &accrualAmount,
				}, nil
			case "9278923470":
				return accrual.OrderAccrual{}, accrual.ErrOrderNotRegistered
			default:
				return accrual.OrderAccrual{}, errors.New("500 internal error")
			}
		},
	}

	w, err := worker.NewAccrualWorker(store, client, nil, worker.Config{
		PollInterval: 500 * time.Millisecond,
		Workers:      3,
	})
	require.NoError(t, err)

	retryAfter, err := w.ProcessOnce(context.Background())
	require.NoError(t, err)
	assert.Zero(t, retryAfter)

	assert.Len(t, updated, 1)
	assert.Equal(t, domain.OrderStatusProcessed, updated["12345678903"])

	assert.Len(t, deferred, 2)
	assert.Equal(t, time.Second, deferred["9278923470"])
	assert.Equal(t, time.Second, deferred["2377225624"])
}

func TestAccrualWorker_ProcessOnce_RateLimitReturnsDelay(t *testing.T) {
	t.Parallel()

	var (
		calls          atomic.Int32
		retryScheduled atomic.Int32
	)
	store := &stubOrderStore{
		getPendingFn: func(ctx context.Context, limit int) ([]domain.Order, error) {
			return []domain.Order{
				{Number: "1", Status: domain.OrderStatusNew},
				{Number: "2", Status: domain.OrderStatusNew},
				{Number: "3", Status: domain.OrderStatusNew},
			}, nil
		},
		updateFn: func(ctx context.Context, number string, status domain.OrderStatus, val *decimal.Decimal) error {
			return nil
		},
		scheduleRetryFn: func(ctx context.Context, number string, baseDelay, maxDelay time.Duration) error {
			retryScheduled.Add(1)
			return nil
		},
	}

	client := &stubAccrualClient{
		getFn: func(ctx context.Context, orderNumber string) (accrual.OrderAccrual, error) {
			calls.Add(1)
			return accrual.OrderAccrual{}, &accrual.RateLimitError{RetryAfter: 45 * time.Second}
		},
	}

	w, err := worker.NewAccrualWorker(store, client, nil, worker.Config{Workers: 1})
	require.NoError(t, err)

	retryAfter, err := w.ProcessOnce(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 45*time.Second, retryAfter)
	assert.Equal(t, int32(1), calls.Load(), "worker should stop batch immediately on 429")
	assert.Zero(t, retryScheduled.Load(), "rate-limited orders should not incur per-order backoff")
}

func TestAccrualWorker_Run_GracefulShutdown(t *testing.T) {
	t.Parallel()

	polled := make(chan struct{}, 1)
	store := &stubOrderStore{
		getPendingFn: func(ctx context.Context, limit int) ([]domain.Order, error) {
			select {
			case polled <- struct{}{}:
			default:
			}
			return nil, nil
		},
		updateFn: func(ctx context.Context, number string, status domain.OrderStatus, val *decimal.Decimal) error {
			return nil
		},
	}

	w, err := worker.NewAccrualWorker(store, &stubAccrualClient{}, nil, worker.Config{
		PollInterval: 20 * time.Millisecond,
	})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- w.Run(ctx)
	}()

	<-polled
	cancel()

	select {
	case runErr := <-done:
		require.NoError(t, runErr)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for accrual worker to stop")
	}
}
