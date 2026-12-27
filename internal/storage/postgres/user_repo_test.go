package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/domain"
	"github.com/astre-ash/gophermart/internal/storage/postgres"
	"github.com/astre-ash/gophermart/migrations"
)

func TestNewUserRepository_NilPool(t *testing.T) {
	t.Parallel()

	repo, err := postgres.NewUserRepository(nil)
	require.ErrorIs(t, err, postgres.ErrNilPool)
	assert.Nil(t, repo)
}

func TestUserRepository_Integration(t *testing.T) {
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

	repo, err := postgres.NewUserRepository(pool)
	require.NoError(t, err)

	uniqueLogin := fmt.Sprintf("user_%d", time.Now().UnixNano())
	created, err := repo.CreateUser(ctx, uniqueLogin, "hashed-password")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", created.ID)
	})

	assert.Positive(t, created.ID)
	assert.Equal(t, uniqueLogin, created.Login)
	assert.Equal(t, "hashed-password", created.PasswordHash)
	assert.True(t, created.Balance.IsZero())
	assert.True(t, created.Withdrawn.IsZero())

	_, err = repo.CreateUser(ctx, uniqueLogin, "another-hash")
	require.ErrorIs(t, err, domain.ErrUserAlreadyExists)

	found, err := repo.GetByLogin(ctx, uniqueLogin)
	require.NoError(t, err)
	assert.Equal(t, created.ID, found.ID)
	assert.Equal(t, created.Login, found.Login)
	assert.Equal(t, created.PasswordHash, found.PasswordHash)

	_, err = repo.GetByLogin(ctx, uniqueLogin+"_missing")
	require.ErrorIs(t, err, domain.ErrUserNotFound)
}
