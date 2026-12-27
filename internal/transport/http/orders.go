package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	stdhttp "net/http"
	"strings"
	"time"

	"github.com/astre-ash/gophermart/internal/domain"
	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

const maxOrderBodyBytes = 64 << 10 // 64 KiB

// OrderService defines order submission and retrieval use cases required by HTTP handlers.
type OrderService interface {
	SubmitOrder(ctx context.Context, userID int64, number string) error
	ListOrders(ctx context.Context, userID int64) ([]domain.Order, error)
}

// OrdersHandler handles HTTP endpoints for uploading and listing customer orders.
type OrdersHandler struct {
	service OrderService
	log     *slog.Logger
}

// NewOrdersHandler constructs an OrdersHandler with the provided service and logger.
func NewOrdersHandler(service OrderService, log *slog.Logger) (*OrdersHandler, error) {
	if log == nil {
		return nil, fmt.Errorf("%w: logger", ErrNilDependency)
	}

	return &OrdersHandler{
		service: service,
		log:     log,
	}, nil
}

type orderResponse struct {
	Number     string       `json:"number"`
	Status     string       `json:"status"`
	Accrual    *json.Number `json:"accrual,omitempty"`
	UploadedAt string       `json:"uploaded_at"`
}

// Upload handles POST /api/user/orders.
// It reads a plain-text order number and submits it for accrual processing.
func (h *OrdersHandler) Upload(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		w.WriteHeader(stdhttp.StatusUnauthorized)
		return
	}

	r.Body = stdhttp.MaxBytesReader(w, r.Body, maxOrderBodyBytes)
	defer func() {
		_ = r.Body.Close()
	}()

	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(stdhttp.StatusBadRequest)
		return
	}

	number := strings.TrimSpace(string(body))
	if number == "" {
		w.WriteHeader(stdhttp.StatusBadRequest)
		return
	}

	if err := h.service.SubmitOrder(r.Context(), userID, number); err != nil {
		switch {
		case errors.Is(err, domain.ErrOrderAlreadyUploaded):
			w.WriteHeader(stdhttp.StatusOK)

		case errors.Is(err, domain.ErrOrderConflict):
			w.WriteHeader(stdhttp.StatusConflict)

		case errors.Is(err, domain.ErrInvalidOrderNumber):
			w.WriteHeader(stdhttp.StatusUnprocessableEntity)

		case errors.Is(err, domain.ErrUnauthenticated):
			w.WriteHeader(stdhttp.StatusUnauthorized)

		default:
			h.log.ErrorContext(r.Context(), "failed to submit order", slog.Any("error", err))
			w.WriteHeader(stdhttp.StatusInternalServerError)
		}
		return
	}

	w.WriteHeader(stdhttp.StatusAccepted)
}

// List handles GET /api/user/orders.
// It returns the authenticated user's uploaded orders sorted from newest to oldest.
func (h *OrdersHandler) List(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		w.WriteHeader(stdhttp.StatusUnauthorized)
		return
	}

	orders, err := h.service.ListOrders(r.Context(), userID)
	if err != nil {
		if errors.Is(err, domain.ErrUnauthenticated) {
			w.WriteHeader(stdhttp.StatusUnauthorized)
			return
		}

		h.log.ErrorContext(r.Context(), "failed to list orders", slog.Any("error", err))
		w.WriteHeader(stdhttp.StatusInternalServerError)
		return
	}

	if len(orders) == 0 {
		w.WriteHeader(stdhttp.StatusNoContent)
		return
	}

	resp := make([]orderResponse, 0, len(orders))
	for _, o := range orders {
		item := orderResponse{
			Number:     o.Number,
			Status:     string(o.Status),
			UploadedAt: o.UploadedAt.Format(time.RFC3339),
		}

		if o.Accrual != nil && o.Accrual.IsPositive() {
			num := json.Number(o.Accrual.String())
			item.Accrual = &num
		}

		resp = append(resp, item)
	}

	payload, err := json.Marshal(resp)
	if err != nil {
		h.log.ErrorContext(r.Context(), "failed to marshal orders response", slog.Any("error", err))
		w.WriteHeader(stdhttp.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(stdhttp.StatusOK)
	_, _ = w.Write(payload)
}
