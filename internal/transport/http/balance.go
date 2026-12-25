package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	stdhttp "net/http"
	"time"

	"github.com/shopspring/decimal"

	"github.com/astre-ash/gophermart/internal/domain"
	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

const maxBalanceBodyBytes = 1 << 20 // 1 MiB

// BalanceService defines the balance and withdrawal use cases required by HTTP handlers.
type BalanceService interface {
	GetBalance(ctx context.Context, userID int64) (domain.Balance, error)
	Withdraw(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error
	ListWithdrawals(ctx context.Context, userID int64) ([]domain.Withdrawal, error)
}

// BalanceHandler handles HTTP endpoints for user balance and point withdrawals.
type BalanceHandler struct {
	service BalanceService
	log     *slog.Logger
}

// NewBalanceHandler constructs a BalanceHandler with the provided service and logger.
func NewBalanceHandler(service BalanceService, log *slog.Logger) (*BalanceHandler, error) {
	if log == nil {
		return nil, fmt.Errorf("%w: logger", ErrNilDependency)
	}
	return &BalanceHandler{
		service: service,
		log:     log,
	}, nil
}

type balanceResponse struct {
	Current   json.Number `json:"current"`
	Withdrawn json.Number `json:"withdrawn"`
}

type withdrawRequest struct {
	Order string          `json:"order"`
	Sum   decimal.Decimal `json:"sum"`
}

type withdrawalResponse struct {
	Order       string      `json:"order"`
	Sum         json.Number `json:"sum"`
	ProcessedAt string      `json:"processed_at"`
}

// GetBalance handles GET /api/user/balance.
func (h *BalanceHandler) GetBalance(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		w.WriteHeader(stdhttp.StatusUnauthorized)
		return
	}

	bal, err := h.service.GetBalance(r.Context(), userID)
	if err != nil {
		if errors.Is(err, domain.ErrUnauthenticated) {
			w.WriteHeader(stdhttp.StatusUnauthorized)
			return
		}
		h.log.ErrorContext(r.Context(), "failed to get user balance", slog.Any("error", err))
		w.WriteHeader(stdhttp.StatusInternalServerError)
		return
	}

	resp := balanceResponse{
		Current:   json.Number(bal.Current.String()),
		Withdrawn: json.Number(bal.Withdrawn.String()),
	}

	payload, err := json.Marshal(resp)
	if err != nil {
		h.log.ErrorContext(r.Context(), "failed to marshal balance response", slog.Any("error", err))
		w.WriteHeader(stdhttp.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(stdhttp.StatusOK)
	_, _ = w.Write(payload)
}

// Withdraw handles POST /api/user/balance/withdraw.
func (h *BalanceHandler) Withdraw(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		w.WriteHeader(stdhttp.StatusUnauthorized)
		return
	}

	req, decoded := decodeWithdrawRequest(w, r)
	if !decoded {
		return
	}

	if err := h.service.Withdraw(r.Context(), userID, req.Order, req.Sum); err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidOrderNumber):
			w.WriteHeader(stdhttp.StatusUnprocessableEntity)

		case errors.Is(err, domain.ErrInsufficientFunds):
			w.WriteHeader(stdhttp.StatusPaymentRequired)

		case errors.Is(err, domain.ErrInvalidAmount):
			w.WriteHeader(stdhttp.StatusBadRequest)

		case errors.Is(err, domain.ErrUnauthenticated):
			w.WriteHeader(stdhttp.StatusUnauthorized)

		default:
			h.log.ErrorContext(r.Context(), "failed to withdraw points", slog.Any("error", err))
			w.WriteHeader(stdhttp.StatusInternalServerError)
		}
		return
	}

	w.WriteHeader(stdhttp.StatusOK)
}

// ListWithdrawals handles GET /api/user/withdrawals.
func (h *BalanceHandler) ListWithdrawals(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		w.WriteHeader(stdhttp.StatusUnauthorized)
		return
	}

	withdrawals, err := h.service.ListWithdrawals(r.Context(), userID)
	if err != nil {
		if errors.Is(err, domain.ErrUnauthenticated) {
			w.WriteHeader(stdhttp.StatusUnauthorized)
			return
		}
		h.log.ErrorContext(r.Context(), "failed to list withdrawals", slog.Any("error", err))
		w.WriteHeader(stdhttp.StatusInternalServerError)
		return
	}

	if len(withdrawals) == 0 {
		w.WriteHeader(stdhttp.StatusNoContent)
		return
	}

	resp := make([]withdrawalResponse, 0, len(withdrawals))
	for _, item := range withdrawals {
		resp = append(resp, withdrawalResponse{
			Order:       item.OrderNumber,
			Sum:         json.Number(item.Amount.String()),
			ProcessedAt: item.ProcessedAt.Format(time.RFC3339),
		})
	}

	payload, err := json.Marshal(resp)
	if err != nil {
		h.log.ErrorContext(r.Context(), "failed to marshal withdrawals response", slog.Any("error", err))
		w.WriteHeader(stdhttp.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(stdhttp.StatusOK)
	_, _ = w.Write(payload)
}

func decodeWithdrawRequest(w stdhttp.ResponseWriter, r *stdhttp.Request) (withdrawRequest, bool) {
	r.Body = stdhttp.MaxBytesReader(w, r.Body, maxBalanceBodyBytes)
	defer func() {
		_ = r.Body.Close()
	}()

	var req withdrawRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		w.WriteHeader(stdhttp.StatusBadRequest)
		return withdrawRequest{}, false
	}

	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		w.WriteHeader(stdhttp.StatusBadRequest)
		return withdrawRequest{}, false
	}

	return req, true
}
