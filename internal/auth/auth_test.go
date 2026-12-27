package auth_test

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/astre-ash/gophermart/internal/auth"
	"github.com/astre-ash/gophermart/internal/domain"
)

func TestBcryptHasher(t *testing.T) {
	t.Parallel()

	hasher := auth.NewBcryptHasher(bcrypt.MinCost)

	t.Run("hashes and verifies password", func(t *testing.T) {
		t.Parallel()

		hash, err := hasher.Hash("correct-horse-battery")
		require.NoError(t, err)
		assert.NotEmpty(t, hash)
		assert.NotEqual(t, "correct-horse-battery", hash)

		require.NoError(t, hasher.Compare(hash, "correct-horse-battery"))
	})

	t.Run("mismatched password returns ErrInvalidCredentials", func(t *testing.T) {
		t.Parallel()

		hash, err := hasher.Hash("secret123")
		require.NoError(t, err)

		err = hasher.Compare(hash, "wrong-password")
		require.ErrorIs(t, err, domain.ErrInvalidCredentials)
	})

	t.Run("empty password returns ErrInvalidInput", func(t *testing.T) {
		t.Parallel()

		_, err := hasher.Hash("")
		require.ErrorIs(t, err, domain.ErrInvalidInput)
	})

	t.Run("password longer than 72 bytes is rejected cleanly", func(t *testing.T) {
		t.Parallel()

		longPass := strings.Repeat("a", 73)
		_, err := hasher.Hash(longPass)
		require.ErrorIs(t, err, domain.ErrInvalidInput)

		hash, err := hasher.Hash("short")
		require.NoError(t, err)
		err = hasher.Compare(hash, longPass)
		require.ErrorIs(t, err, domain.ErrInvalidCredentials)
	})
}

func TestJWTManager(t *testing.T) {
	t.Parallel()

	t.Run("constructor validation", func(t *testing.T) {
		t.Parallel()

		_, err := auth.NewJWTManager("", time.Hour)
		require.ErrorIs(t, err, auth.ErrEmptySecret)

		_, err = auth.NewJWTManager("secret", 0)
		require.ErrorIs(t, err, auth.ErrInvalidTokenTTL)
	})

	manager, err := auth.NewJWTManager("test-secret", time.Hour)
	require.NoError(t, err)

	t.Run("generates and parses valid token", func(t *testing.T) {
		t.Parallel()

		token, err := manager.Generate(42)
		require.NoError(t, err)
		assert.NotEmpty(t, token)

		userID, err := manager.Parse(token)
		require.NoError(t, err)
		assert.Equal(t, int64(42), userID)
	})

	t.Run("rejects invalid, empty, wrong-secret, and expired tokens", func(t *testing.T) {
		t.Parallel()

		_, err := manager.Parse("")
		require.ErrorIs(t, err, domain.ErrUnauthenticated)

		_, err = manager.Parse("not.a.jwt")
		require.ErrorIs(t, err, domain.ErrUnauthenticated)

		otherManager, err := auth.NewJWTManager("other-secret", time.Hour)
		require.NoError(t, err)
		otherToken, err := otherManager.Generate(7)
		require.NoError(t, err)

		_, err = manager.Parse(otherToken)
		require.ErrorIs(t, err, domain.ErrUnauthenticated)

		expiredToken := jwt.NewWithClaims(jwt.SigningMethodHS256, struct {
			UserID int64 `json:"uid"`
			jwt.RegisteredClaims
		}{
			UserID: 7,
			RegisteredClaims: jwt.RegisteredClaims{
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Minute)),
			},
		})
		signedExpired, err := expiredToken.SignedString([]byte("test-secret"))
		require.NoError(t, err)

		_, err = manager.Parse(signedExpired)
		require.ErrorIs(t, err, domain.ErrUnauthenticated)
	})
}
