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

type stubBalanceService struct {
	getBalanceFn      func(ctx context.Context, userID int64) (domain.Balance, error)
	withdrawFn        func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error
	listWithdrawalsFn func(ctx context.Context, userID int64) ([]domain.Withdrawal, error)
}

func (s *stubBalanceService) GetBalance(ctx context.Context, userID int64) (domain.Balance, error) {
	return s.getBalanceFn(ctx, userID)
}

func (s *stubBalanceService) Withdraw(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
	return s.withdrawFn(ctx, userID, orderNumber, amount)
}

func (s *stubBalanceService) ListWithdrawals(ctx context.Context, userID int64) ([]domain.Withdrawal, error) {
	return s.listWithdrawalsFn(ctx, userID)
}

func TestNewBalanceHandler(t *testing.T) {
	t.Parallel()

	t.Run("returns ErrNilDependency when logger is nil", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewBalanceHandler(&stubBalanceService{}, nil)
		require.ErrorIs(t, err, httpapi.ErrNilDependency)
		assert.ErrorContains(t, err, "logger")
		assert.Nil(t, h)
	})

	t.Run("succeeds with non-nil logger", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewBalanceHandler(&stubBalanceService{}, newTestLogger())
		require.NoError(t, err)
		assert.NotNil(t, h)
	})
}

func TestBalanceHandler_GetBalance(t *testing.T) {
	t.Parallel()

	t.Run("returns 200 with numeric current and withdrawn", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewBalanceHandler(&stubBalanceService{
			getBalanceFn: func(ctx context.Context, userID int64) (domain.Balance, error) {
				assert.Equal(t, int64(9), userID)
				return domain.Balance{
					Current:   decimal.RequireFromString("500.5"),
					Withdrawn: decimal.RequireFromString("42"),
				}, nil
			},
		}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/balance", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), 9))
		rec := httptest.NewRecorder()

		h.GetBalance(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, stdhttp.StatusOK, res.StatusCode)
		assert.Equal(t, "application/json", res.Header.Get("Content-Type"))

		raw, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.JSONEq(t, `{"current":500.5,"withdrawn":42}`, string(raw))
	})

	t.Run("returns 401 when unauthenticated", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewBalanceHandler(&stubBalanceService{}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/balance", nil)
		rec := httptest.NewRecorder()

		h.GetBalance(rec, req)
		assert.Equal(t, stdhttp.StatusUnauthorized, rec.Code)
	})

	t.Run("returns 401 when service returns ErrUnauthenticated", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewBalanceHandler(&stubBalanceService{
			getBalanceFn: func(ctx context.Context, userID int64) (domain.Balance, error) {
				return domain.Balance{}, domain.ErrUnauthenticated
			},
		}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/balance", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), 9))
		rec := httptest.NewRecorder()

		h.GetBalance(rec, req)
		assert.Equal(t, stdhttp.StatusUnauthorized, rec.Code)
	})

	t.Run("returns 500 on service error", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewBalanceHandler(&stubBalanceService{
			getBalanceFn: func(ctx context.Context, userID int64) (domain.Balance, error) {
				return domain.Balance{}, errors.New("db error")
			},
		}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/balance", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), 9))
		rec := httptest.NewRecorder()

		h.GetBalance(rec, req)
		assert.Equal(t, stdhttp.StatusInternalServerError, rec.Code)
	})
}

func TestBalanceHandler_Withdraw(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		userID     int64
		body       string
		service    *stubBalanceService
		wantStatus int
	}{
		{
			name:   "successful withdrawal returns 200",
			userID: 9,
			body:   `{"order":"2377225624","sum":751}`,
			service: &stubBalanceService{
				withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
					assert.Equal(t, int64(9), userID)
					assert.Equal(t, "2377225624", orderNumber)
					assert.Equal(t, "751", amount.String())
					return nil
				},
			},
			wantStatus: stdhttp.StatusOK,
		},
		{
			name:       "unauthenticated returns 401",
			userID:     0,
			body:       `{"order":"2377225624","sum":751}`,
			service:    &stubBalanceService{},
			wantStatus: stdhttp.StatusUnauthorized,
		},
		{
			name:       "invalid JSON returns 400",
			userID:     9,
			body:       `{"order":"2377225624"`,
			service:    &stubBalanceService{},
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "trailing JSON data returns 400",
			userID:     9,
			body:       `{"order":"2377225624","sum":10}{}`,
			service:    &stubBalanceService{},
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "body exceeding max size returns 400",
			userID:     9,
			body:       `{"order":"` + strings.Repeat("1", 1<<20) + `","sum":10}`,
			service:    &stubBalanceService{},
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:   "insufficient funds returns 402",
			userID: 9,
			body:   `{"order":"2377225624","sum":751}`,
			service: &stubBalanceService{
				withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
					return domain.ErrInsufficientFunds
				},
			},
			wantStatus: stdhttp.StatusPaymentRequired,
		},
		{
			name:   "invalid order number returns 422",
			userID: 9,
			body:   `{"order":"123456","sum":10}`,
			service: &stubBalanceService{
				withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
					return domain.ErrInvalidOrderNumber
				},
			},
			wantStatus: stdhttp.StatusUnprocessableEntity,
		},
		{
			name:   "invalid amount returns 400",
			userID: 9,
			body:   `{"order":"2377225624","sum":0}`,
			service: &stubBalanceService{
				withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
					return domain.ErrInvalidAmount
				},
			},
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:   "unauthenticated error from service returns 401",
			userID: 9,
			body:   `{"order":"2377225624","sum":10}`,
			service: &stubBalanceService{
				withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
					return domain.ErrUnauthenticated
				},
			},
			wantStatus: stdhttp.StatusUnauthorized,
		},
		{
			name:   "unexpected error returns 500",
			userID: 9,
			body:   `{"order":"2377225624","sum":10}`,
			service: &stubBalanceService{
				withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
					return errors.New("tx failed")
				},
			},
			wantStatus: stdhttp.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h, err := httpapi.NewBalanceHandler(tc.service, newTestLogger())
			require.NoError(t, err)

			req := httptest.NewRequest(stdhttp.MethodPost, "/api/user/balance/withdraw", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			if tc.userID > 0 {
				req = req.WithContext(middleware.ContextWithUserID(req.Context(), tc.userID))
			}

			rec := httptest.NewRecorder()
			h.Withdraw(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func TestBalanceHandler_ListWithdrawals(t *testing.T) {
	t.Parallel()

	t.Run("returns 200 with RFC3339 timestamps and numeric sum", func(t *testing.T) {
		t.Parallel()

		ts := time.Date(2026, 12, 9, 16, 9, 57, 0, time.FixedZone("MSK", 3*3600))
		h, err := httpapi.NewBalanceHandler(&stubBalanceService{
			listWithdrawalsFn: func(ctx context.Context, userID int64) ([]domain.Withdrawal, error) {
				assert.Equal(t, int64(9), userID)
				return []domain.Withdrawal{
					{
						ID:          1,
						UserID:      9,
						OrderNumber: "2377225624",
						Amount:      decimal.RequireFromString("500"),
						ProcessedAt: ts,
					},
				}, nil
			},
		}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/withdrawals", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), 9))
		rec := httptest.NewRecorder()

		h.ListWithdrawals(rec, req)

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
		require.Len(t, items, 1)
		assert.Equal(t, "2377225624", items[0]["order"])
		assert.Equal(t, float64(500), items[0]["sum"])
		assert.Equal(t, "2026-12-09T16:09:57+03:00", items[0]["processed_at"])
	})

	t.Run("returns 204 when no withdrawals exist", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewBalanceHandler(&stubBalanceService{
			listWithdrawalsFn: func(ctx context.Context, userID int64) ([]domain.Withdrawal, error) {
				return nil, nil
			},
		}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/withdrawals", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), 9))
		rec := httptest.NewRecorder()

		h.ListWithdrawals(rec, req)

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

		h, err := httpapi.NewBalanceHandler(&stubBalanceService{}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/withdrawals", nil)
		rec := httptest.NewRecorder()

		h.ListWithdrawals(rec, req)
		assert.Equal(t, stdhttp.StatusUnauthorized, rec.Code)
	})

	t.Run("returns 401 when service returns ErrUnauthenticated", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewBalanceHandler(&stubBalanceService{
			listWithdrawalsFn: func(ctx context.Context, userID int64) ([]domain.Withdrawal, error) {
				return nil, domain.ErrUnauthenticated
			},
		}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/withdrawals", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), 9))
		rec := httptest.NewRecorder()

		h.ListWithdrawals(rec, req)
		assert.Equal(t, stdhttp.StatusUnauthorized, rec.Code)
	})

	t.Run("returns 500 on service error", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewBalanceHandler(&stubBalanceService{
			listWithdrawalsFn: func(ctx context.Context, userID int64) ([]domain.Withdrawal, error) {
				return nil, errors.New("query failed")
			},
		}, newTestLogger())
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodGet, "/api/user/withdrawals", nil)
		req = req.WithContext(middleware.ContextWithUserID(req.Context(), 9))
		rec := httptest.NewRecorder()

		h.ListWithdrawals(rec, req)
		assert.Equal(t, stdhttp.StatusInternalServerError, rec.Code)
	})
}
