package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// AuthCookieName is the HTTP cookie name used to store the authentication JWT token.
const AuthCookieName = "auth_token"

type contextKey int

const userIDContextKey contextKey = iota

// ErrNilDependency is returned when a required middleware dependency is nil.
var ErrNilDependency = errors.New("middleware dependency cannot be nil")

// TokenParser validates a raw authentication token and returns the authenticated user ID.
type TokenParser interface {
	Parse(token string) (int64, error)
}

// contextWithUserID returns a copy of ctx carrying the authenticated userID.
func contextWithUserID(ctx context.Context, userID int64) context.Context {
	return context.WithValue(ctx, userIDContextKey, userID)
}

// UserIDFromContext extracts the authenticated user ID from ctx, if present and valid.
// It returns (0, false) when ctx is nil, the user ID is absent, or the stored ID is not positive.
func UserIDFromContext(ctx context.Context) (int64, bool) {
	if ctx == nil {
		return 0, false
	}
	userID, ok := ctx.Value(userIDContextKey).(int64)
	if !ok || userID <= 0 {
		return 0, false
	}
	return userID, true
}

// Auth enforces user authentication via the Authorization header or AuthCookieName cookie.
// Unauthenticated requests receive HTTP 401 Unauthorized.
func Auth(parser TokenParser) (func(http.Handler) http.Handler, error) {
	if parser == nil {
		return nil, fmt.Errorf("%w: token parser", ErrNilDependency)
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := extractToken(r)
			if !ok {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}

			userID, err := parser.Parse(token)
			if err != nil || userID <= 0 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}

			ctx := contextWithUserID(r.Context(), userID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}, nil
}

func extractToken(r *http.Request) (string, bool) {
	if authHeader := strings.TrimSpace(r.Header.Get("Authorization")); authHeader != "" {
		const bearerPrefix = "Bearer "
		if len(authHeader) >= len(bearerPrefix) && strings.EqualFold(authHeader[:len(bearerPrefix)], bearerPrefix) {
			token := strings.TrimSpace(authHeader[len(bearerPrefix):])
			return token, token != ""
		}
		return authHeader, true
	}

	cookie, err := r.Cookie(AuthCookieName)
	if err != nil {
		return "", false
	}

	token := strings.TrimSpace(cookie.Value)
	return token, token != ""
}
