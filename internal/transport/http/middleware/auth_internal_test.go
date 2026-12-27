package middleware

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestContextWithUserID(t *testing.T) {
	t.Parallel()

	t.Run("returns false when stored user ID is non-positive", func(t *testing.T) {
		t.Parallel()

		for _, invalidID := range []int64{0, -1} {
			ctx := contextWithUserID(context.Background(), invalidID)
			uid, ok := UserIDFromContext(ctx)
			assert.False(t, ok)
			assert.Zero(t, uid)
		}
	})

	t.Run("returns false when stored value has unexpected type", func(t *testing.T) {
		t.Parallel()

		ctx := context.WithValue(context.Background(), userIDContextKey, "42")
		uid, ok := UserIDFromContext(ctx)
		assert.False(t, ok)
		assert.Zero(t, uid)
	})

	t.Run("returns true when stored user ID is positive", func(t *testing.T) {
		t.Parallel()

		ctx := contextWithUserID(context.Background(), 42)
		uid, ok := UserIDFromContext(ctx)
		assert.True(t, ok)
		assert.Equal(t, int64(42), uid)
	})
}
