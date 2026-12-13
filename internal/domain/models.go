package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

type OrderStatus string

const (
	OrderStatusNew        OrderStatus = "NEW"
	OrderStatusProcessing OrderStatus = "PROCESSING"
	OrderStatusInvalid    OrderStatus = "INVALID"
	OrderStatusProcessed  OrderStatus = "PROCESSED"
)

func (s OrderStatus) IsFinal() bool {
	return s == OrderStatusInvalid || s == OrderStatusProcessed
}

func (s OrderStatus) IsValid() bool {
	switch s {
	case OrderStatusNew, OrderStatusProcessing, OrderStatusInvalid, OrderStatusProcessed:
		return true
	default:
		return false
	}
}

type User struct {
	ID           int64
	Login        string
	PasswordHash string
	Balance      decimal.Decimal
	Withdrawn    decimal.Decimal
	CreatedAt    time.Time
}

type Order struct {
	Number     string
	UserID     int64
	Status     OrderStatus
	Accrual    *decimal.Decimal
	UploadedAt time.Time
}

type Balance struct {
	Current   decimal.Decimal
	Withdrawn decimal.Decimal
}

type Withdrawal struct {
	ID          int64
	UserID      int64
	OrderNumber string
	Amount      decimal.Decimal
	ProcessedAt time.Time
}
