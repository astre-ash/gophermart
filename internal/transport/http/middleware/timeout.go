package middleware

import (
	"context"
	"net/http"
	"time"
)

// Timeout sets a request-scoped deadline on r.Context() for downstream handlers,
// database queries, and service calls. Non-positive durations are ignored.
func Timeout(d time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if d <= 0 {
				next.ServeHTTP(w, r)
				return
			}

			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
