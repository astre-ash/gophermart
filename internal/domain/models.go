package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

// OrderStatus represents the loyalty calculation lifecycle state of an order.
type OrderStatus string

const (
	// OrderStatusNew means the order has been uploaded but not yet sent for calculation.
	OrderStatusNew OrderStatus = "NEW"

	// OrderStatusProcessing means the accrual calculation is currently in progress.
	OrderStatusProcessing OrderStatus = "PROCESSING"

	// OrderStatusInvalid means the accrual system rejected the order; no points will be awarded.
	OrderStatusInvalid OrderStatus = "INVALID"

	// OrderStatusProcessed means the calculation finished and any eligible points were credited.
	OrderStatusProcessed OrderStatus = "PROCESSED"
)

// IsFinal reports whether the order status is terminal and no longer needs accrual polling.
func (s OrderStatus) IsFinal() bool {
	return s == OrderStatusInvalid || s == OrderStatusProcessed
}

// IsValid reports whether the status is one of the recognized domain order statuses.
func (s OrderStatus) IsValid() bool {
	switch s {
	case OrderStatusNew, OrderStatusProcessing, OrderStatusInvalid, OrderStatusProcessed:
		return true
	default:
		return false
	}
}

// User represents a registered customer in the Gophermart loyalty system.
type User struct {
	ID           int64
	Login        string
	PasswordHash string
	Balance      decimal.Decimal
	Withdrawn    decimal.Decimal
	CreatedAt    time.Time
}

// Order represents a customer order submitted for loyalty points accrual.
type Order struct {
	Number     string
	UserID     int64
	Status     OrderStatus
	Accrual    *decimal.Decimal
	UploadedAt time.Time
}

// Balance represents a user's current available points and lifetime withdrawn total.
type Balance struct {
	Current   decimal.Decimal
	Withdrawn decimal.Decimal
}

// Withdrawal represents a loyalty points deduction used to pay for a new order.
type Withdrawal struct {
	ID          int64
	UserID      int64
	OrderNumber string
	Amount      decimal.Decimal
	ProcessedAt time.Time
}
