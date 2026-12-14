package domain

import "errors"

var (
	ErrUserAlreadyExists  = errors.New("user already exists")
	ErrInvalidCredentials = errors.New("invalid login or password")
	ErrUnauthenticated    = errors.New("user is not authenticated")
	ErrUserNotFound       = errors.New("user not found")
	ErrInvalidInput       = errors.New("invalid input")

	ErrInvalidOrderNumber   = errors.New("invalid order number")
	ErrOrderAlreadyUploaded = errors.New("order already uploaded by current user")
	ErrOrderConflict        = errors.New("order already uploaded by another user")
	ErrOrderNotFound        = errors.New("order not found")

	ErrInsufficientFunds = errors.New("insufficient funds")
	ErrInvalidAmount     = errors.New("invalid amount")
)
