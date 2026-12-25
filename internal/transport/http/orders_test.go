package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/domain"
	httpapi "github.com/astre-ash/gophermart/internal/transport/http"
	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

type stubOrderService struct {
	submitFn func(ctx context.Context, userID int64, number string) error
	listFn   func(ctx context.Context, userID int64) ([]domain.Order, error)
}

func (s *stubOrderService) SubmitOrder(ctx context.Context, userID int64, number string) error {
	return s.submitFn(ctx, userID, number)
}

func (s *stubOrderService) ListOrders(ctx context.Context, userID int64) ([]domain.Order, error) {
	return s.listFn(ctx, userID)
}

func TestNewOrdersHandler(t *testing.T) {
	t.Parallel()

	t.Run("returns ErrNilDependency when logger is nil", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewOrdersHandler(&stubOrderService{}, nil)
		require.ErrorIs(t, err, httpapi.ErrNilDependency)
		assert.ErrorContains(t, err, "logger")
		assert.Nil(t, h)
	})

	t.Run("succeeds with non-nil logger", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewOrdersHandler(&stubOrderService{}, newTestLogger())
		require.NoError(t, err)
		assert.NotNil(t, h)
	})
}

func TestOrdersHandler_Upload(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		userID     int64
		body       string
		service    *stubOrderService
		wantStatus int
	}{
		{
			name:   "new order returns 202 and trims surrounding whitespace",
			userID: 11,
			body:   "12345678903\n",
			service: &stubOrderService{
				submitFn: func(ctx context.Context, userID int64, number string) error {
					assert.Equal(t, int64(11), userID)
					assert.Equal(t, "12345678903", number)
					return nil
				},
			},
			wantStatus: stdhttp.StatusAccepted,
		},
		{
			name:   "order already uploaded by same user returns 200",
			userID: 11,
			body:   "12345678903",
			service: &stubOrderService{
				submitFn: func(ctx context.Context, userID int64, number string) error {
					return domain.ErrOrderAlreadyUploaded
				},
			},
			wantStatus: stdhttp.StatusOK,
		},
		{
			name:   "order uploaded by another user returns 409",
			userID: 11,
			body:   "12345678903",
			service: &stubOrderService{
				submitFn: func(ctx context.Context, userID int64, number string) error {
					return domain.ErrOrderConflict
				},
			},
			wantStatus: stdhttp.StatusConflict,
		},
		{
			name:   "invalid order number returns 422",
			userID: 11,
			body:   "123456",
			service: &stubOrderService{
				submitFn: func(ctx context.Context, userID int64, number string) error {
					return domain.ErrInvalidOrderNumber
				},
			},
			wantStatus: stdhttp.StatusUnprocessableEntity,
		},
		{
			name:   "unauthenticated error from service returns 401",
			userID: 11,
			body:   "12345678903",
			service: &stubOrderService{
				submitFn: func(ctx context.Context, userID int64, number string) error {
					return domain.ErrUnauthenticated
				},
			},
			wantStatus: stdhttp.StatusUnauthorized,
		},
		{
			name:       "empty body returns 400",
			userID:     11,
			body:       "   \n",
			service:    &stubOrderService{},
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "body exceeding max size returns 400",
			userID:     11,
			body:       strings.Repeat("1", (64<<10)+1),
			service:    &stubOrderService{},
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "missing user in context returns 401",
			userID:     0,
			body:       "12345678903",
			service:    &stubOrderService{},
			wantStatus: stdhttp.StatusUnauthorized,
		},
		{
			name:   "unexpected error returns 500",
			userID: 11,
			body:   "12345678903",
			service: &stubOrderService{
				submitFn: func(ctx context.Context, userID int64, number string) error {
					return errors.New("db down")
				},
			},
			wantStatus: stdhttp.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h, err := httpapi.NewOrdersHandler(tc.service, newTestLogger())
			require.NoError(t, err)

			req := httptest.NewRequest(stdhttp.MethodPost, "/api/user/orders", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "text/plain")
			if tc.userID > 0 {
				req = req.WithContext(middleware.ContextWithUserID(req.Context(), tc.userID))
			}

			rec := httptest.NewRecorder()
			h.Upload(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func TestOrdersHandler_List(t *testing.T) {
	t.Parallel()

	t.Run("returns 200 with RFC3339 timestamps and optional numeric accrual", func(t *testing.T) {
		t.Parallel()

		accrual := decimal.RequireFromString("500.5")
		t1 := time.Date(2026, 12, 10, 15, 15, 45, 0, time.FixedZone("MSK", 3*3600))
		t2 := time.Date(2026, 12, 10, 15, 12, 1, 0, time.FixedZone("MSK", 3*3600))

		h, err := httpapi.NewOrdersHandler(&stubOrderService{
			listFn: func(ctx context.Context, userID int64) ([]domain.Order, error) {
				assert.Equal(t, int64(11), userID)
				return []domain.Order{
					{Number: "9278923470", Status: domain.OrderStatusProcessed, Accrual: &accrual, UploadedAt: t1},
					{Number: "12345678903", Status: domain.OrderStatusProcessing, Accrual: nil, UploadedAt: t2},
				}, nil
			},
		}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/orders", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), 11))
		rec := httptest.NewRecorder()

		h.List(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, stdhttp.StatusOK, res.StatusCode)
		assert.Equal(t, "application/json", res.Header.Get("Content-Type"))

		raw, err := io.ReadAll(res.Body)
		require.NoError(t, err)

		var items []map[string]any
		require.NoError(t, json.Unmarshal(raw, &items))
		require.Len(t, items, 2)

		assert.Equal(t, "9278923470", items[0]["number"])
		assert.Equal(t, "PROCESSED", items[0]["status"])
		assert.Equal(t, 500.5, items[0]["accrual"])
		assert.Equal(t, "2026-12-10T15:15:45+03:00", items[0]["uploaded_at"])

		assert.Equal(t, "12345678903", items[1]["number"])
		assert.Equal(t, "PROCESSING", items[1]["status"])
		_, hasAccrual := items[1]["accrual"]
		assert.False(t, hasAccrual, "accrual field must be omitted when nil")
		assert.Equal(t, "2026-12-10T15:12:01+03:00", items[1]["uploaded_at"])
	})

	t.Run("returns 204 when user has no orders", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewOrdersHandler(&stubOrderService{
			listFn: func(ctx context.Context, userID int64) ([]domain.Order, error) {
				return nil, nil
			},
		}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/orders", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), 11))
		rec := httptest.NewRecorder()

		h.List(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, stdhttp.StatusNoContent, res.StatusCode)
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Empty(t, body)
	})

	t.Run("returns 401 when unauthenticated", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewOrdersHandler(&stubOrderService{}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/orders", nil)
		rec := httptest.NewRecorder()

		h.List(rec, req)
		assert.Equal(t, stdhttp.StatusUnauthorized, rec.Code)
	})

	t.Run("returns 401 when service returns ErrUnauthenticated", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewOrdersHandler(&stubOrderService{
			listFn: func(ctx context.Context, userID int64) ([]domain.Order, error) {
				return nil, domain.ErrUnauthenticated
			},
		}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/orders", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), 11))
		rec := httptest.NewRecorder()

		h.List(rec, req)
		assert.Equal(t, stdhttp.StatusUnauthorized, rec.Code)
	})

	t.Run("returns 500 on unexpected error", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewOrdersHandler(&stubOrderService{
			listFn: func(ctx context.Context, userID int64) ([]domain.Order, error) {
				return nil, errors.New("query failed")
			},
		}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/orders", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), 11))
		rec := httptest.NewRecorder()

		h.List(rec, req)
		assert.Equal(t, stdhttp.StatusInternalServerError, rec.Code)
	})
}
