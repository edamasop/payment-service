package service

import (
	"context"
	"errors"
	"testing"

	orderclient "payment-service/internal/client/order"
	"payment-service/internal/model"
	"payment-service/internal/schema"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
	"github.com/sirupsen/logrus"
)

type fakeOrderReader struct {
	order *schema.OrderSnapshot
	err   error
	calls int
}

func (f *fakeOrderReader) Get(context.Context, int64) (*schema.OrderSnapshot, error) {
	f.calls++
	return f.order, f.err
}

type fakePaymentRepository struct {
	live *model.Payment
	err  error
}

func (f *fakePaymentRepository) Create(context.Context, *model.Payment) error { return nil }
func (f *fakePaymentRepository) Update(context.Context, *model.Payment) error { return nil }
func (f *fakePaymentRepository) GetByID(context.Context, int64) (*model.Payment, error) {
	return nil, nil
}
func (f *fakePaymentRepository) GetByOrderID(context.Context, int64) (*model.Payment, error) {
	return nil, nil
}
func (f *fakePaymentRepository) GetLiveByOrderID(context.Context, int64) (*model.Payment, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.live == nil {
		return nil, pgx.ErrNoRows
	}
	return f.live, nil
}
func (f *fakePaymentRepository) GetByIDForUpdate(context.Context, int64) (*model.Payment, error) {
	return nil, nil
}
func (f *fakePaymentRepository) Delete(context.Context, int64) error { return nil }

func TestInitializePaymentValidation(t *testing.T) {
	existing := &model.Payment{ID: 9, OrderID: 42, CustomerID: 5, Status: model.PaymentPending}

	tests := []struct {
		name        string
		orderID     int64
		live        *model.Payment
		liveErr     error
		order       *schema.OrderSnapshot
		orderErr    error
		wantErrIs   error
		wantErr     bool
		wantPayment int64
		wantCalls   int
	}{
		{
			name:      "invalid order id",
			orderID:   0,
			wantErrIs: ErrInvalidArgument,
		},
		{
			name:        "existing live payment is reused",
			orderID:     42,
			live:        existing,
			wantPayment: 9,
		},
		{
			name:      "order not found",
			orderID:   42,
			orderErr:  orderclient.ErrNotFound,
			wantErrIs: ErrOrderNotFound,
			wantCalls: 1,
		},
		{
			name:      "order service unavailable",
			orderID:   42,
			orderErr:  orderclient.ErrUnavailable,
			wantErrIs: ErrOrderServiceUnavailable,
			wantCalls: 1,
		},
		{
			name:      "paid order is not payable",
			orderID:   42,
			order:     &schema.OrderSnapshot{ID: 42, CustomerID: 5, Status: "PAID", TotalAmount: decimal.NewFromInt(100), Currency: "KZT"},
			wantErrIs: ErrOrderNotPayable,
			wantCalls: 1,
		},
		{
			name:      "invalid amount is rejected",
			orderID:   42,
			order:     &schema.OrderSnapshot{ID: 42, CustomerID: 5, Status: "CREATED", TotalAmount: decimal.Zero, Currency: "KZT"},
			wantErrIs: ErrInvalidArgument,
			wantCalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := &fakeOrderReader{order: tt.order, err: tt.orderErr}
			service := NewPaymentService(
				&fakePaymentRepository{live: tt.live, err: tt.liveErr},
				nil,
				nil,
				reader,
				logrus.NewEntry(logrus.New()),
				"",
				"http://gateway.invalid",
			)

			result, err := service.InitializePayment(context.Background(), tt.orderID, 0, true)

			if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
				t.Fatalf("expected %v, got %v", tt.wantErrIs, err)
			}
			if tt.wantErr && err == nil {
				t.Fatal("expected an error, got nil")
			}
			if tt.wantPayment != 0 && (result == nil || result.PaymentID != tt.wantPayment) {
				t.Fatalf("expected payment %d, got %#v", tt.wantPayment, result)
			}
			if reader.calls != tt.wantCalls {
				t.Fatalf("order reader calls: got %d want %d", reader.calls, tt.wantCalls)
			}
		})
	}
}
