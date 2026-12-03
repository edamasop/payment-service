package idempotency

import "errors"

var ErrKeyConflict = errors.New("idempotency key reused with a different request")
