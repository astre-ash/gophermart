package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/domain"
	"github.com/astre-ash/gophermart/internal/storage/postgres"
	"github.com/astre-ash/gophermart/migrations"
)

func TestNewOrderRepository_NilPool(t *testing.T) {
	t.Parallel()

	repo, err := postgres.NewOrderRepository(nil)
	require.ErrorIs(t, err, postgres.ErrNilPool)
	assert.Nil(t, repo)
}

func TestOrderRepository_Integration(t *testing.T) {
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
	orderRepo, err := postgres.NewOrderRepository(pool)
	require.NoError(t, err)

	suffix := time.Now().UnixNano()
	user1, err := userRepo.CreateUser(ctx, fmt.Sprintf("order_u1_%d", suffix), "hash1")
	require.NoError(t, err)
	user2, err := userRepo.CreateUser(ctx, fmt.Sprintf("order_u2_%d", suffix), "hash2")
	require.NoError(t, err)

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id IN ($1, $2)", user1.ID, user2.ID)
	})

	emptyOrders, err := orderRepo.GetOrdersByUserID(ctx, user1.ID)
	require.NoError(t, err)
	assert.Empty(t, emptyOrders)

	orderNum1 := fmt.Sprintf("%d1", suffix)
	orderNum2 := fmt.Sprintf("%d2", suffix)

	created1, err := orderRepo.CreateOrder(ctx, user1.ID, orderNum1)
	require.NoError(t, err)
	assert.Equal(t, orderNum1, created1.Number)
	assert.Equal(t, user1.ID, created1.UserID)
	assert.Equal(t, domain.OrderStatusNew, created1.Status)
	assert.Nil(t, created1.Accrual)

	_, err = orderRepo.CreateOrder(ctx, user1.ID, orderNum1)
	require.ErrorIs(t, err, domain.ErrOrderAlreadyUploaded)

	_, err = orderRepo.CreateOrder(ctx, user2.ID, orderNum1)
	require.ErrorIs(t, err, domain.ErrOrderConflict)

	_, err = orderRepo.CreateOrder(ctx, user1.ID, orderNum2)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, "UPDATE orders SET uploaded_at = NOW() - INTERVAL '1 hour' WHERE number = $1", orderNum1)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "UPDATE orders SET status = 'PROCESSED', accrual = 500.5 WHERE number = $1", orderNum2)
	require.NoError(t, err)

	orders, err := orderRepo.GetOrdersByUserID(ctx, user1.ID)
	require.NoError(t, err)
	require.Len(t, orders, 2)

	assert.Equal(t, orderNum2, orders[0].Number)
	assert.Equal(t, domain.OrderStatusProcessed, orders[0].Status)
	require.NotNil(t, orders[0].Accrual)
	assert.Equal(t, "500.5", orders[0].Accrual.String())

	assert.Equal(t, orderNum1, orders[1].Number)
	assert.Equal(t, domain.OrderStatusNew, orders[1].Status)
	assert.Nil(t, orders[1].Accrual)
}

func TestOrderRepository_AccrualLifecycle_Integration(t *testing.T) {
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
	orderRepo, err := postgres.NewOrderRepository(pool)
	require.NoError(t, err)
	balanceRepo, err := postgres.NewBalanceRepository(pool)
	require.NoError(t, err)

	suffix := time.Now().UnixNano()
	user, err := userRepo.CreateUser(ctx, fmt.Sprintf("accrual_u_%d", suffix), "hash")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", user.ID)
	})

	numProcessed := fmt.Sprintf("%d11", suffix)
	numInvalid := fmt.Sprintf("%d22", suffix)

	_, err = orderRepo.CreateOrder(ctx, user.ID, numProcessed)
	require.NoError(t, err)
	_, err = orderRepo.CreateOrder(ctx, user.ID, numInvalid)
	require.NoError(t, err)

	pending, err := orderRepo.GetPendingOrders(ctx, 100)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(pending), 2)

	require.NoError(t, orderRepo.UpdateOrderAccrual(ctx, numProcessed, domain.OrderStatusProcessing, nil))

	accrualVal := decimal.RequireFromString("500.5")
	require.NoError(t, orderRepo.UpdateOrderAccrual(ctx, numProcessed, domain.OrderStatusProcessed, &accrualVal))

	require.NoError(t, orderRepo.UpdateOrderAccrual(ctx, numProcessed, domain.OrderStatusProcessed, &accrualVal))

	require.NoError(t, orderRepo.UpdateOrderAccrual(ctx, numInvalid, domain.OrderStatusInvalid, nil))

	bal, err := balanceRepo.GetBalance(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, "500.5", bal.Current.String())

	pendingAfter, err := orderRepo.GetPendingOrders(ctx, 100)
	require.NoError(t, err)
	for _, o := range pendingAfter {
		assert.NotEqual(t, numProcessed, o.Number)
		assert.NotEqual(t, numInvalid, o.Number)
	}
}
