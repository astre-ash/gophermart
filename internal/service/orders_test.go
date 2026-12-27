package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/domain"
	"github.com/astre-ash/gophermart/internal/service"
)

type stubOrderRepo struct {
	createFn func(ctx context.Context, userID int64, number string) (domain.Order, error)
	listFn   func(ctx context.Context, userID int64) ([]domain.Order, error)
}

func (s *stubOrderRepo) CreateOrder(ctx context.Context, userID int64, number string) (domain.Order, error) {
	return s.createFn(ctx, userID, number)
}

func (s *stubOrderRepo) GetOrdersByUserID(ctx context.Context, userID int64) ([]domain.Order, error) {
	return s.listFn(ctx, userID)
}

func TestNewOrderService_NilRepo(t *testing.T) {
	t.Parallel()

	svc, err := service.NewOrderService(nil)
	require.ErrorIs(t, err, service.ErrNilDependency)
	assert.Nil(t, svc)
}

func TestOrderService_SubmitOrder(t *testing.T) {
	t.Parallel()

	dbErr := errors.New("db error")

	tests := []struct {
		name      string
		userID    int64
		number    string
		repo      *stubOrderRepo
		wantErrIs error
	}{
		{
			name:   "valid new order succeeds",
			userID: 5,
			number: "12345678903",
			repo: &stubOrderRepo{
				createFn: func(ctx context.Context, userID int64, number string) (domain.Order, error) {
					assert.Equal(t, int64(5), userID)
					assert.Equal(t, "12345678903", number)
					return domain.Order{Number: number, UserID: userID, Status: domain.OrderStatusNew}, nil
				},
			},
		},
		{
			name:      "invalid user id returns ErrUnauthenticated",
			userID:    0,
			number:    "12345678903",
			repo:      &stubOrderRepo{},
			wantErrIs: domain.ErrUnauthenticated,
		},
		{
			name:   "invalid Luhn order does not hit repository",
			userID: 5,
			number: "12345678904",
			repo: &stubOrderRepo{
				createFn: func(ctx context.Context, userID int64, number string) (domain.Order, error) {
					t.Fatal("repository should not be called for invalid Luhn number")
					return domain.Order{}, nil
				},
			},
			wantErrIs: domain.ErrInvalidOrderNumber,
		},
		{
			name:   "duplicate by same user returns ErrOrderAlreadyUploaded",
			userID: 5,
			number: "12345678903",
			repo: &stubOrderRepo{
				createFn: func(ctx context.Context, userID int64, number string) (domain.Order, error) {
					return domain.Order{}, domain.ErrOrderAlreadyUploaded
				},
			},
			wantErrIs: domain.ErrOrderAlreadyUploaded,
		},
		{
			name:   "uploaded by another user returns ErrOrderConflict",
			userID: 5,
			number: "12345678903",
			repo: &stubOrderRepo{
				createFn: func(ctx context.Context, userID int64, number string) (domain.Order, error) {
					return domain.Order{}, domain.ErrOrderConflict
				},
			},
			wantErrIs: domain.ErrOrderConflict,
		},
		{
			name:   "unexpected storage error propagates",
			userID: 5,
			number: "12345678903",
			repo: &stubOrderRepo{
				createFn: func(ctx context.Context, userID int64, number string) (domain.Order, error) {
					return domain.Order{}, dbErr
				},
			},
			wantErrIs: dbErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			svc, err := service.NewOrderService(tc.repo)
			require.NoError(t, err)

			err = svc.SubmitOrder(context.Background(), tc.userID, tc.number)
			if tc.wantErrIs != nil {
				require.ErrorIs(t, err, tc.wantErrIs)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestOrderService_ListOrders(t *testing.T) {
	t.Parallel()

	accrual := decimal.RequireFromString("500")
	now := time.Now().UTC()
	expected := []domain.Order{
		{Number: "9278923470", UserID: 5, Status: domain.OrderStatusProcessed, Accrual: &accrual, UploadedAt: now},
	}

	t.Run("returns user orders", func(t *testing.T) {
		t.Parallel()

		svc, err := service.NewOrderService(&stubOrderRepo{
			listFn: func(ctx context.Context, userID int64) ([]domain.Order, error) {
				assert.Equal(t, int64(5), userID)
				return expected, nil
			},
		})
		require.NoError(t, err)

		got, err := svc.ListOrders(context.Background(), 5)
		require.NoError(t, err)
		assert.Equal(t, expected, got)
	})

	t.Run("invalid user id returns ErrUnauthenticated", func(t *testing.T) {
		t.Parallel()

		svc, err := service.NewOrderService(&stubOrderRepo{})
		require.NoError(t, err)

		_, err = svc.ListOrders(context.Background(), 0)
		require.ErrorIs(t, err, domain.ErrUnauthenticated)
	})
}
