package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/astre-ash/gophermart/internal/domain"
)

func TestOrderStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		status    domain.OrderStatus
		wantValid bool
		wantFinal bool
	}{
		{
			name:      "NEW is valid and non-final",
			status:    domain.OrderStatusNew,
			wantValid: true,
			wantFinal: false,
		},
		{
			name:      "PROCESSING is valid and non-final",
			status:    domain.OrderStatusProcessing,
			wantValid: true,
			wantFinal: false,
		},
		{
			name:      "INVALID is valid and final",
			status:    domain.OrderStatusInvalid,
			wantValid: true,
			wantFinal: true,
		},
		{
			name:      "PROCESSED is valid and final",
			status:    domain.OrderStatusProcessed,
			wantValid: true,
			wantFinal: true,
		},
		{
			name:      "unknown status is invalid and non-final",
			status:    domain.OrderStatus("REGISTERED"),
			wantValid: false,
			wantFinal: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.wantValid, tc.status.IsValid())
			assert.Equal(t, tc.wantFinal, tc.status.IsFinal())
		})
	}
}
