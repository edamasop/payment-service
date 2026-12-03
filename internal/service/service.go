package service

import (
	"context"

	orderclient "payment-service/internal/client/order"
	"payment-service/internal/config"
	"payment-service/internal/repository"
	"payment-service/internal/schema"

	"github.com/sirupsen/logrus"
)

type Payment interface {
	// InitializePayment is the explicit payment command. The order id is the
	// only client input; amount/customer/currency are read from order-service.
	InitializePayment(ctx context.Context, orderID, customerID int64, isAdmin bool) (*schema.PaymentResult, error)

	Refund(ctx context.Context, orderID, customerID int64, isAdmin bool) (*schema.PaymentResult, error)

	ProcessWebhook(ctx context.Context, params schema.WebhookParams) error

	GetStatusByOrderID(ctx context.Context, orderID string) (*schema.PaymentStatusInfo, error)
}

type Services struct {
	Payment Payment
}

func NewServices(
	cfg *config.Config,
	repos *repository.Repositories,
	orderClient *orderclient.Client,
	log *logrus.Logger,
) *Services {
	return &Services{
		Payment: NewPaymentService(
			repos.Payment,
			repos.Outbox,
			repos.TxManager,
			orderClient,
			logrus.NewEntry(log),
			cfg.PaymentWebhookURL,
			cfg.PaymentGatewayURL,
		),
	}
}
