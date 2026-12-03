package repository

import (
	"context"
	"payment-service/internal/model"
	"payment-service/internal/repository/postgres"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Payment interface {
	Create(ctx context.Context, p *model.Payment) error
	Update(ctx context.Context, p *model.Payment) error
	GetByID(ctx context.Context, id int64) (*model.Payment, error)
	// GetByOrderID returns the most recent attempt for an order (any status).
	GetByOrderID(ctx context.Context, orderID int64) (*model.Payment, error)
	// GetLiveByOrderID returns the pending or successful payment of an order.
	GetLiveByOrderID(ctx context.Context, orderID int64) (*model.Payment, error)
	// GetByIDForUpdate locks the row inside a transaction.
	GetByIDForUpdate(ctx context.Context, id int64) (*model.Payment, error)
	Delete(ctx context.Context, id int64) error
}

// Idempotency stores the first response for a customer-scoped API key.
type Idempotency interface {
	Execute(ctx context.Context, ownerID int64, key, requestHash string, action func(context.Context) (int, []byte, error)) (status int, response []byte, replayed bool, err error)
}

type Outbox interface {
	Create(ctx context.Context, event *model.OutboxEvent) error
	GetByID(ctx context.Context, id int64) (*model.OutboxEvent, error)
	Update(ctx context.Context, event *model.OutboxEvent) error
	Delete(ctx context.Context, id int64) error
	GetUnpublished(ctx context.Context, limit int) ([]*model.OutboxEvent, error)
	ClaimUnpublished(ctx context.Context, limit int, lease time.Duration) ([]*model.OutboxEvent, error)
	MarkPublished(ctx context.Context, id int64) error
	Park(ctx context.Context, id int64, reason string) error
	DeletePublishedBefore(ctx context.Context, before time.Time) (int64, error)
	CountPending(ctx context.Context) (pending int64, parked int64, err error)
}

type Repositories struct {
	Payment     Payment
	Idempotency Idempotency
	Outbox      Outbox
	TxManager   TxManager
}

func NewRepositories(db *pgxpool.Pool) *Repositories {
	return &Repositories{
		Payment:     postgres.NewPaymentRepository(db),
		Idempotency: postgres.NewIdempotencyRepository(db),
		Outbox:      postgres.NewOutboxRepository(db),
		TxManager:   postgres.NewTxManager(db),
	}
}
