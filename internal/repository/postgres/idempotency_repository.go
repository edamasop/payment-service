package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"payment-service/internal/idempotency"
)

type IdempotencyRepository struct{ db *pgxpool.Pool }

func NewIdempotencyRepository(db *pgxpool.Pool) *IdempotencyRepository {
	return &IdempotencyRepository{db: db}
}

func (r *IdempotencyRepository) Execute(ctx context.Context, ownerID int64, key, requestHash string, action func(context.Context) (int, []byte, error)) (int, []byte, bool, error) {
	conn, err := r.db.Acquire(ctx)
	if err != nil {
		return 0, nil, false, err
	}
	defer conn.Release()

	lockKey := fmt.Sprintf("%d:%s", ownerID, key)
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1, 0))`, lockKey); err != nil {
		return 0, nil, false, err
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock(hashtextextended($1, 0))`, lockKey)
	}()

	var status int
	var storedHash string
	var response []byte
	err = conn.QueryRow(ctx, `SELECT status, request_hash, response FROM idempotency_keys WHERE owner_id = $1 AND key = $2`, ownerID, key).Scan(&status, &storedHash, &response)
	if errors.Is(err, pgx.ErrNoRows) {
		status, response, err = action(ctx)
		if err != nil {
			return 0, nil, false, err
		}
		_, err = conn.Exec(ctx, `INSERT INTO idempotency_keys (owner_id, key, request_hash, status, response) VALUES ($1, $2, $3, $4, $5)`, ownerID, key, requestHash, status, response)
		if err != nil {
			return 0, nil, false, err
		}
		return status, response, false, nil
	}
	if err != nil {
		return 0, nil, false, err
	}
	if storedHash != requestHash {
		return 0, nil, false, idempotency.ErrKeyConflict
	}
	return status, response, true, nil
}
