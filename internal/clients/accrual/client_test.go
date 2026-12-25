package accrual_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/clients/accrual"
	"github.com/astre-ash/gophermart/internal/domain"
)

func TestNewClient_Validation(t *testing.T) {
	t.Parallel()

	client, err := accrual.NewClient("   ", 0, nil)
	require.ErrorIs(t, err, accrual.ErrEmptyBaseURL)
	assert.Nil(t, client)
}

func TestClient_GetOrderAccrual(t *testing.T) {
	t.Parallel()
	pastDate := time.Now().UTC().Add(-10 * time.Second).Format(http.TimeFormat)

	tests := []struct {
		name               string
		handler            http.HandlerFunc
		wantStatus         domain.OrderStatus
		wantAccrual        string
		wantNilAccrual     bool
		wantErr            bool
		wantErrIs          error
		wantRetryAfter     time.Duration
		wantWarnRetryAfter string
	}{
		{
			name: "200 OK PROCESSED with accrual",
			handler: func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/api/orders/12345678903", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"order":"12345678903","status":"PROCESSED","accrual":500.5}`))
			},
			wantStatus:  domain.OrderStatusProcessed,
			wantAccrual: "500.5",
		},
		{
			name: "200 OK REGISTERED maps to PROCESSING without accrual",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"order":"12345678903","status":"REGISTERED"}`))
			},
			wantStatus:     domain.OrderStatusProcessing,
			wantNilAccrual: true,
		},
		{
			name: "200 OK INVALID maps to INVALID",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"order":"12345678903","status":"INVALID"}`))
			},
			wantStatus:     domain.OrderStatusInvalid,
			wantNilAccrual: true,
		},
		{
			name: "204 No Content returns ErrOrderNotRegistered",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			},
			wantErrIs: accrual.ErrOrderNotRegistered,
		},
		{
			name: "429 Too Many Requests parses numeric Retry-After",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "45")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte("No more than N requests per minute allowed"))
			},
			wantErrIs:      accrual.ErrRateLimited,
			wantRetryAfter: 45 * time.Second,
		},
		{
			name: "429 Too Many Requests parses HTTP-date Retry-After",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", time.Now().UTC().Add(30*time.Second).Format(http.TimeFormat))
				w.WriteHeader(http.StatusTooManyRequests)
			},
			wantErrIs: accrual.ErrRateLimited,
		},
		{
			name: "429 Too Many Requests falls back to 60s when header is missing",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusTooManyRequests)
			},
			wantErrIs:      accrual.ErrRateLimited,
			wantRetryAfter: 60 * time.Second,
		},

		{
			name: "429 Too Many Requests logs warning on invalid Retry-After",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "invalid-delay")
				w.WriteHeader(http.StatusTooManyRequests)
			},
			wantErrIs:          accrual.ErrRateLimited,
			wantRetryAfter:     60 * time.Second,
			wantWarnRetryAfter: "invalid-delay",
		},
		{
			name: "429 Too Many Requests logs warning on non-positive Retry-After",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
			},
			wantErrIs:          accrual.ErrRateLimited,
			wantRetryAfter:     60 * time.Second,
			wantWarnRetryAfter: "0",
		},
		{
			name: "429 Too Many Requests logs warning on overflowing Retry-After seconds",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "9999999999999")
				w.WriteHeader(http.StatusTooManyRequests)
			},
			wantErrIs:          accrual.ErrRateLimited,
			wantRetryAfter:     60 * time.Second,
			wantWarnRetryAfter: "9999999999999",
		},
		{
			name: "429 Too Many Requests logs warning on past HTTP-date Retry-After",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", pastDate)
				w.WriteHeader(http.StatusTooManyRequests)
			},
			wantErrIs:          accrual.ErrRateLimited,
			wantRetryAfter:     60 * time.Second,
			wantWarnRetryAfter: pastDate,
		},
		{
			name: "500 Internal Server Error returns error",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantErr: true,
		},
		{
			name: "unknown status in 200 JSON returns error",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"order":"12345678903","status":"WEIRD"}`))
			},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(tc.handler)
			defer srv.Close()

			var logBuf bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

			client, err := accrual.NewClient(srv.URL, 2*time.Second, log)
			require.NoError(t, err)

			got, err := client.GetOrderAccrual(context.Background(), "12345678903")

			if tc.wantWarnRetryAfter != "" {
				var entry struct {
					Level      string `json:"level"`
					Order      string `json:"order"`
					RetryAfter string `json:"retry_after"`
					Error      string `json:"error"`
				}
				require.NoError(t, json.Unmarshal(logBuf.Bytes(), &entry))
				assert.Equal(t, "WARN", entry.Level)
				assert.Equal(t, "12345678903", entry.Order)
				assert.Equal(t, tc.wantWarnRetryAfter, entry.RetryAfter)
				assert.NotEmpty(t, entry.Error)
			} else {
				assert.Empty(t, logBuf.String())
			}

			if tc.wantErr || tc.wantErrIs != nil {
				require.Error(t, err)
				if tc.wantErrIs != nil {
					require.ErrorIs(t, err, tc.wantErrIs)
				}
				if tc.wantRetryAfter > 0 {
					var rlErr *accrual.RateLimitError
					require.ErrorAs(t, err, &rlErr)
					assert.Equal(t, tc.wantRetryAfter, rlErr.RetryAfter)
				}
				return
			}

			require.NoError(t, err)
			assert.Equal(t, "12345678903", got.Order)
			assert.Equal(t, tc.wantStatus, got.Status)
			if tc.wantNilAccrual {
				assert.Nil(t, got.Accrual)
			} else {
				require.NotNil(t, got.Accrual)
				assert.Equal(t, tc.wantAccrual, got.Accrual.String())
			}
		})
	}
}
