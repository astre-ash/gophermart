package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/domain"
	"github.com/astre-ash/gophermart/internal/storage/postgres"
	"github.com/astre-ash/gophermart/migrations"
)

func TestNewBalanceRepository_NilPool(t *testing.T) {
	t.Parallel()

	repo, err := postgres.NewBalanceRepository(nil)
	require.ErrorIs(t, err, postgres.ErrNilPool)
	assert.Nil(t, repo)
}

func TestBalanceRepository_Integration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URI")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URI is not set; skipping PostgreSQL integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := postgres.NewPool(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	require.NoError(t, postgres.Migrate(ctx, pool, migrations.FS))

	userRepo, err := postgres.NewUserRepository(pool)
	require.NoError(t, err)
	balanceRepo, err := postgres.NewBalanceRepository(pool)
	require.NoError(t, err)

	user, err := userRepo.CreateUser(ctx, fmt.Sprintf("bal_u_%d", time.Now().UnixNano()), "hash")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", user.ID)
	})

	bal, err := balanceRepo.GetBalance(ctx, user.ID)
	require.NoError(t, err)
	assert.True(t, bal.Current.IsZero())
	assert.True(t, bal.Withdrawn.IsZero())

	emptyWithdrawals, err := balanceRepo.GetWithdrawalsByUserID(ctx, user.ID)
	require.NoError(t, err)
	assert.Empty(t, emptyWithdrawals)

	_, err = pool.Exec(ctx, "UPDATE users SET balance = 500.5 WHERE id = $1", user.ID)
	require.NoError(t, err)

	err = balanceRepo.Withdraw(ctx, user.ID, "2377225624", decimal.RequireFromString("600"))
	require.ErrorIs(t, err, domain.ErrInsufficientFunds)

	require.NoError(t, balanceRepo.Withdraw(ctx, user.ID, "2377225624", decimal.RequireFromString("200.25")))
	require.NoError(t, balanceRepo.Withdraw(ctx, user.ID, "12345678903", decimal.RequireFromString("100")))

	bal, err = balanceRepo.GetBalance(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, "300.25", bal.Withdrawn.String())
	assert.Equal(t, "200.25", bal.Current.String())

	_, err = pool.Exec(ctx, `
		UPDATE withdrawals
		SET processed_at = NOW() - INTERVAL '1 hour'
		WHERE user_id = $1 AND order_number = '2377225624'
	`, user.ID)
	require.NoError(t, err)

	withdrawals, err := balanceRepo.GetWithdrawalsByUserID(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, withdrawals, 2)

	assert.Equal(t, "12345678903", withdrawals[0].OrderNumber)
	assert.Equal(t, "100", withdrawals[0].Amount.String())
	assert.Equal(t, "2377225624", withdrawals[1].OrderNumber)
	assert.Equal(t, "200.25", withdrawals[1].Amount.String())

	_, err = balanceRepo.GetBalance(ctx, -999)
	require.ErrorIs(t, err, domain.ErrUserNotFound)
}

func TestBalanceRepository_ConcurrentWithdraw_Integration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URI")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URI is not set; skipping PostgreSQL integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := postgres.NewPool(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	require.NoError(t, postgres.Migrate(ctx, pool, migrations.FS))

	userRepo, err := postgres.NewUserRepository(pool)
	require.NoError(t, err)
	balanceRepo, err := postgres.NewBalanceRepository(pool)
	require.NoError(t, err)

	user, err := userRepo.CreateUser(ctx, fmt.Sprintf("race_u_%d", time.Now().UnixNano()), "hash")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", user.ID)
	})

	_, err = pool.Exec(ctx, "UPDATE users SET balance = 1000 WHERE id = $1", user.ID)
	require.NoError(t, err)

	const workers = 10
	withdrawAmount := decimal.RequireFromString("300")
	start := make(chan struct{})
	results := make(chan error, workers)

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			<-start
			orderNum := fmt.Sprintf("12345678903%d", idx)
			results <- balanceRepo.Withdraw(ctx, user.ID, orderNum, withdrawAmount)
		}(i)
	}

	close(start)
	wg.Wait()
	close(results)

	var succeeded, insufficient int
	for resErr := range results {
		switch {
		case resErr == nil:
			succeeded++
		case errors.Is(resErr, domain.ErrInsufficientFunds):
			insufficient++
		default:
			t.Fatalf("unexpected error in concurrent withdraw: %v", resErr)
		}
	}

	assert.Equal(t, 3, succeeded, "exactly 3 withdrawals of 300 should succeed out of 1000 balance")
	assert.Equal(t, 7, insufficient, "remaining 7 concurrent withdrawals must fail with ErrInsufficientFunds")

	bal, err := balanceRepo.GetBalance(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, "100", bal.Current.String())
	assert.Equal(t, "900", bal.Withdrawn.String())

	withdrawals, err := balanceRepo.GetWithdrawalsByUserID(ctx, user.ID)
	require.NoError(t, err)
	assert.Len(t, withdrawals, 3)
}
