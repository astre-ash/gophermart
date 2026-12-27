package postgres_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/storage/postgres"
	"github.com/astre-ash/gophermart/migrations"
)

func TestNewPool_Validation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("empty DSN returns ErrEmptyDSN", func(t *testing.T) {
		t.Parallel()

		pool, err := postgres.NewPool(ctx, "")
		require.ErrorIs(t, err, postgres.ErrEmptyDSN)
		assert.Nil(t, pool)
	})

	t.Run("malformed DSN returns error", func(t *testing.T) {
		t.Parallel()

		pool, err := postgres.NewPool(ctx, "postgres://localhost:notaport/db")
		require.Error(t, err)
		assert.Nil(t, pool)
	})
}

func TestMigrate_Validation(t *testing.T) {
	t.Parallel()

	err := postgres.Migrate(context.Background(), nil, migrations.FS)
	require.ErrorIs(t, err, postgres.ErrNilPool)
}

func TestPoolAndMigrate_Integration(t *testing.T) {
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
	require.NoError(t, postgres.Migrate(ctx, pool, migrations.FS))

	var usersTable, ordersTable, withdrawalsTable *string
	err = pool.QueryRow(ctx, `
		SELECT
			to_regclass('public.users'),
			to_regclass('public.orders'),
			to_regclass('public.withdrawals')
	`).Scan(&usersTable, &ordersTable, &withdrawalsTable)
	require.NoError(t, err)

	require.NotNil(t, usersTable)
	require.NotNil(t, ordersTable)
	require.NotNil(t, withdrawalsTable)
	assert.Equal(t, "users", *usersTable)
	assert.Equal(t, "orders", *ordersTable)
	assert.Equal(t, "withdrawals", *withdrawalsTable)
}
