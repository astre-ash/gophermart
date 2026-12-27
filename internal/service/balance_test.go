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

type stubBalanceRepo struct {
	getBalanceFn  func(ctx context.Context, userID int64) (domain.Balance, error)
	withdrawFn    func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error
	withdrawalsFn func(ctx context.Context, userID int64) ([]domain.Withdrawal, error)
}

func (s *stubBalanceRepo) GetBalance(ctx context.Context, userID int64) (domain.Balance, error) {
	return s.getBalanceFn(ctx, userID)
}

func (s *stubBalanceRepo) Withdraw(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
	return s.withdrawFn(ctx, userID, orderNumber, amount)
}

func (s *stubBalanceRepo) GetWithdrawalsByUserID(ctx context.Context, userID int64) ([]domain.Withdrawal, error) {
	return s.withdrawalsFn(ctx, userID)
}

func TestNewBalanceService_NilRepo(t *testing.T) {
	t.Parallel()

	svc, err := service.NewBalanceService(nil)
	require.ErrorIs(t, err, service.ErrNilDependency)
	assert.Nil(t, svc)
}

func TestBalanceService_GetBalance(t *testing.T) {
	t.Parallel()

	t.Run("returns balance for authenticated user", func(t *testing.T) {
		t.Parallel()

		expected := domain.Balance{
			Current:   decimal.RequireFromString("500.5"),
			Withdrawn: decimal.RequireFromString("42"),
		}

		svc, err := service.NewBalanceService(&stubBalanceRepo{
			getBalanceFn: func(ctx context.Context, userID int64) (domain.Balance, error) {
				assert.Equal(t, int64(3), userID)
				return expected, nil
			},
		})
		require.NoError(t, err)

		got, err := svc.GetBalance(context.Background(), 3)
		require.NoError(t, err)
		assert.Equal(t, expected, got)
	})

	t.Run("maps ErrUserNotFound to ErrUnauthenticated", func(t *testing.T) {
		t.Parallel()

		svc, err := service.NewBalanceService(&stubBalanceRepo{
			getBalanceFn: func(ctx context.Context, userID int64) (domain.Balance, error) {
				return domain.Balance{}, domain.ErrUserNotFound
			},
		})
		require.NoError(t, err)

		_, err = svc.GetBalance(context.Background(), 3)
		require.ErrorIs(t, err, domain.ErrUnauthenticated)
	})

	t.Run("rejects zero userID", func(t *testing.T) {
		t.Parallel()

		svc, err := service.NewBalanceService(&stubBalanceRepo{})
		require.NoError(t, err)

		_, err = svc.GetBalance(context.Background(), 0)
		require.ErrorIs(t, err, domain.ErrUnauthenticated)
	})
}

func TestBalanceService_Withdraw(t *testing.T) {
	t.Parallel()

	dbErr := errors.New("tx failed")

	tests := []struct {
		name      string
		userID    int64
		order     string
		amount    decimal.Decimal
		repo      *stubBalanceRepo
		wantErrIs error
	}{
		{
			name:   "valid withdrawal succeeds",
			userID: 5,
			order:  "2377225624",
			amount: decimal.RequireFromString("751"),
			repo: &stubBalanceRepo{
				withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
					assert.Equal(t, int64(5), userID)
					assert.Equal(t, "2377225624", orderNumber)
					assert.Equal(t, "751", amount.String())
					return nil
				},
			},
		},
		{
			name:      "invalid user id returns ErrUnauthenticated",
			userID:    0,
			order:     "2377225624",
			amount:    decimal.RequireFromString("100"),
			repo:      &stubBalanceRepo{},
			wantErrIs: domain.ErrUnauthenticated,
		},
		{
			name:   "invalid order number returns ErrInvalidOrderNumber without hitting repo",
			userID: 5,
			order:  "123456",
			amount: decimal.RequireFromString("100"),
			repo: &stubBalanceRepo{
				withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
					t.Fatal("repository should not be called for invalid order number")
					return nil
				},
			},
			wantErrIs: domain.ErrInvalidOrderNumber,
		},
		{
			name:   "non-positive amount returns ErrInvalidAmount without hitting repo",
			userID: 5,
			order:  "2377225624",
			amount: decimal.Zero,
			repo: &stubBalanceRepo{
				withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
					t.Fatal("repository should not be called for non-positive amount")
					return nil
				},
			},
			wantErrIs: domain.ErrInvalidAmount,
		},
		{
			name:   "insufficient funds propagates ErrInsufficientFunds",
			userID: 5,
			order:  "2377225624",
			amount: decimal.RequireFromString("751"),
			repo: &stubBalanceRepo{
				withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
					return domain.ErrInsufficientFunds
				},
			},
			wantErrIs: domain.ErrInsufficientFunds,
		},
		{
			name:   "unexpected storage error propagates",
			userID: 5,
			order:  "2377225624",
			amount: decimal.RequireFromString("10"),
			repo: &stubBalanceRepo{
				withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
					return dbErr
				},
			},
			wantErrIs: dbErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			svc, err := service.NewBalanceService(tc.repo)
			require.NoError(t, err)

			err = svc.Withdraw(context.Background(), tc.userID, tc.order, tc.amount)
			if tc.wantErrIs != nil {
				require.ErrorIs(t, err, tc.wantErrIs)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestBalanceService_ListWithdrawals(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	expected := []domain.Withdrawal{
		{ID: 1, UserID: 5, OrderNumber: "2377225624", Amount: decimal.RequireFromString("500"), ProcessedAt: now},
	}

	svc, err := service.NewBalanceService(&stubBalanceRepo{
		withdrawalsFn: func(ctx context.Context, userID int64) ([]domain.Withdrawal, error) {
			assert.Equal(t, int64(5), userID)
			return expected, nil
		},
	})
	require.NoError(t, err)

	got, err := svc.ListWithdrawals(context.Background(), 5)
	require.NoError(t, err)
	assert.Equal(t, expected, got)

	_, err = svc.ListWithdrawals(context.Background(), 0)
	require.ErrorIs(t, err, domain.ErrUnauthenticated)
}
