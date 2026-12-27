package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/shopspring/decimal"

	"github.com/astre-ash/gophermart/internal/domain"
)

// BalanceRepository defines persistence operations required by BalanceService.
type BalanceRepository interface {
	GetBalance(ctx context.Context, userID int64) (domain.Balance, error)
	Withdraw(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error
	GetWithdrawalsByUserID(ctx context.Context, userID int64) ([]domain.Withdrawal, error)
}

// BalanceService handles loyalty balance queries, point withdrawals, and withdrawal history.
type BalanceService struct {
	balances BalanceRepository
}

// NewBalanceService constructs a BalanceService with the provided repository.
func NewBalanceService(balances BalanceRepository) (*BalanceService, error) {
	if balances == nil {
		return nil, ErrNilDependency
	}
	return &BalanceService{balances: balances}, nil
}

// GetBalance returns the current available and total withdrawn points for userID.
func (s *BalanceService) GetBalance(ctx context.Context, userID int64) (domain.Balance, error) {
	if userID <= 0 {
		return domain.Balance{}, domain.ErrUnauthenticated
	}

	balance, err := s.balances.GetBalance(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			return domain.Balance{}, domain.ErrUnauthenticated
		}
		return domain.Balance{}, fmt.Errorf("get balance: %w", err)
	}

	return balance, nil
}

// Withdraw validates the target order number and withdrawal amount, then atomically
// deducts points from userID's balance.
func (s *BalanceService) Withdraw(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
	if userID <= 0 {
		return domain.ErrUnauthenticated
	}

	if err := domain.ValidateOrderNumber(orderNumber); err != nil {
		return err
	}

	if !amount.IsPositive() {
		return domain.ErrInvalidAmount
	}

	if err := s.balances.Withdraw(ctx, userID, orderNumber, amount); err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			return domain.ErrUnauthenticated
		}
		return fmt.Errorf("withdraw points: %w", err)
	}

	return nil
}

// ListWithdrawals returns all withdrawals for userID sorted from newest to oldest.
func (s *BalanceService) ListWithdrawals(ctx context.Context, userID int64) ([]domain.Withdrawal, error) {
	if userID <= 0 {
		return nil, domain.ErrUnauthenticated
	}

	withdrawals, err := s.balances.GetWithdrawalsByUserID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list withdrawals: %w", err)
	}

	return withdrawals, nil
}
