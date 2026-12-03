package service

import "errors"

var (
	// ErrInvalidArgument marks a request that can never succeed, so Kafka
	// consumers must not retry it.
	ErrInvalidArgument = errors.New("invalid argument")

	// ErrPaymentNotFound means the referenced payment does not exist.
	ErrPaymentNotFound = errors.New("payment not found")

	// ErrUnsupportedStatus is returned when the gateway reports a status this
	// service has no mapping for.
	ErrUnsupportedStatus = errors.New("unsupported payment status")

	// ErrOrderNotFound means the order referenced by the payment request does
	// not exist in order-service.
	ErrOrderNotFound = errors.New("order not found")

	// ErrOrderNotPayable means the order is already paid, cancelled, or in a
	// state where starting another payment makes no sense.
	ErrOrderNotPayable = errors.New("order is not payable")

	// ErrOrderServiceUnavailable means order-service could not be reached.
	ErrOrderServiceUnavailable = errors.New("order service unavailable")

	// ErrForbidden means the authenticated customer does not own the resource.
	ErrForbidden = errors.New("forbidden")

	// ErrPaymentNotRefundable means only a successful payment can be refunded.
	ErrPaymentNotRefundable = errors.New("payment is not refundable")
)
