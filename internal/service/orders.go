package service

import (
	"context"
	"fmt"

	"github.com/astre-ash/gophermart/internal/domain"
)

// OrderRepository defines persistence operations required by OrderService.
type OrderRepository interface {
	CreateOrder(ctx context.Context, userID int64, number string) (domain.Order, error)
	GetOrdersByUserID(ctx context.Context, userID int64) ([]domain.Order, error)
}

// OrderService handles customer order submission and retrieval.
type OrderService struct {
	orders OrderRepository
}

// NewOrderService constructs an OrderService with the given repository.
func NewOrderService(orders OrderRepository) (*OrderService, error) {
	if orders == nil {
		return nil, ErrNilDependency
	}
	return &OrderService{orders: orders}, nil
}

// SubmitOrder validates the order number using the Luhn algorithm and records it for userID.
// It returns domain.ErrOrderAlreadyUploaded when the same user already submitted this order,
// or domain.ErrOrderConflict when another user already submitted it.
func (s *OrderService) SubmitOrder(ctx context.Context, userID int64, number string) error {
	if userID <= 0 {
		return domain.ErrUnauthenticated
	}

	if err := domain.ValidateOrderNumber(number); err != nil {
		return err
	}

	if _, err := s.orders.CreateOrder(ctx, userID, number); err != nil {
		return fmt.Errorf("create order: %w", err)
	}

	return nil
}

// ListOrders returns all orders uploaded by userID sorted from newest to oldest.
func (s *OrderService) ListOrders(ctx context.Context, userID int64) ([]domain.Order, error) {
	if userID <= 0 {
		return nil, domain.ErrUnauthenticated
	}

	orders, err := s.orders.GetOrdersByUserID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get user orders: %w", err)
	}

	return orders, nil
}
