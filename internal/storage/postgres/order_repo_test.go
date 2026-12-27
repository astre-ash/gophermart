package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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

func TestOrderRepository_FairPolling_Integration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URI")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URI is not set; skipping PostgreSQL integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	adminPool, err := postgres.NewPool(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(adminPool.Close)

	suffix := time.Now().UnixNano()
	schema := fmt.Sprintf("test_fair_poll_%d", suffix)
	quotedSchema := pgx.Identifier{schema}.Sanitize()

	_, err = adminPool.Exec(ctx, "CREATE SCHEMA "+quotedSchema)
	require.NoError(t, err)
	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer dropCancel()
		_, _ = adminPool.Exec(dropCtx, "DROP SCHEMA IF EXISTS "+quotedSchema+" CASCADE")
	})

	poolCfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	if poolCfg.ConnConfig.RuntimeParams == nil {
		poolCfg.ConnConfig.RuntimeParams = make(map[string]string)
	}
	poolCfg.ConnConfig.RuntimeParams["search_path"] = schema

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	require.NoError(t, pool.Ping(ctx))
	require.NoError(t, postgres.Migrate(ctx, pool, migrations.FS))

	userRepo, err := postgres.NewUserRepository(pool)
	require.NoError(t, err)
	orderRepo, err := postgres.NewOrderRepository(pool)
	require.NoError(t, err)

	user, err := userRepo.CreateUser(ctx, fmt.Sprintf("fair_poll_u_%d", suffix), "hash")
	require.NoError(t, err)

	num1 := fmt.Sprintf("%d01", suffix)
	num2 := fmt.Sprintf("%d02", suffix)
	num3 := fmt.Sprintf("%d03", suffix)

	baseTime := time.Now().UTC().Add(-10 * time.Minute)
	for idx, num := range []string{num1, num2, num3} {
		_, err = orderRepo.CreateOrder(ctx, user.ID, num)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, "UPDATE orders SET uploaded_at = $1 WHERE number = $2", baseTime.Add(time.Duration(idx)*time.Second), num)
		require.NoError(t, err)
	}

	batch1, err := orderRepo.GetPendingOrders(ctx, 2)
	require.NoError(t, err)
	require.Len(t, batch1, 2)
	assert.Equal(t, num1, batch1[0].Number)
	assert.Equal(t, num2, batch1[1].Number)

	batch2, err := orderRepo.GetPendingOrders(ctx, 2)
	require.NoError(t, err)
	require.Len(t, batch2, 2)
	assert.Equal(t, num3, batch2[0].Number)
	assert.Equal(t, num1, batch2[1].Number)

	batch3, err := orderRepo.GetPendingOrders(ctx, 2)
	require.NoError(t, err)
	require.Len(t, batch3, 2)
	assert.Equal(t, num2, batch3[0].Number)
	assert.Equal(t, num3, batch3[1].Number)

	num4 := fmt.Sprintf("%d04", suffix)
	_, err = orderRepo.CreateOrder(ctx, user.ID, num4)
	require.NoError(t, err)

	batch4, err := orderRepo.GetPendingOrders(ctx, 1)
	require.NoError(t, err)
	require.Len(t, batch4, 1)
	assert.Equal(t, num4, batch4[0].Number)

	require.NoError(t, orderRepo.ScheduleOrderRetry(ctx, num1, 30*time.Second, 60*time.Second))
	require.NoError(t, orderRepo.ScheduleOrderRetry(ctx, num2, 30*time.Second, 60*time.Second))
	require.NoError(t, orderRepo.ScheduleOrderRetry(ctx, num3, 30*time.Second, 60*time.Second))

	ready, err := orderRepo.GetPendingOrders(ctx, 10)
	require.NoError(t, err)
	require.Len(t, ready, 1)
	assert.Equal(t, num4, ready[0].Number)

	require.NoError(t, orderRepo.UpdateOrderAccrual(ctx, num1, domain.OrderStatusProcessing, nil))

	readyAfterReset, err := orderRepo.GetPendingOrders(ctx, 10)
	require.NoError(t, err)
	numbers := make([]string, 0, len(readyAfterReset))
	for _, o := range readyAfterReset {
		numbers = append(numbers, o.Number)
	}
	assert.Contains(t, numbers, num1)
	assert.NotContains(t, numbers, num2)
	assert.NotContains(t, numbers, num3)
}
