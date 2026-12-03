# payment-service

Starts and tracks payments for orders, requests refunds, and applies signed
gateway callbacks. Payment initiation reads the order from order-service; the
client cannot choose the payment amount.

## HTTP API

The OpenAPI contract for this service is [`openapi/openapi.yaml`](openapi/openapi.yaml).

| Method | Path | Access |
|---|---|---|
| `POST` | `/v1/payments` | Authenticated customer; supports `Idempotency-Key` |
| `GET` | `/v1/payments/orders/{order_id}` | Owner or admin |
| `POST` | `/v1/payments/orders/{order_id}/refund` | Owner or admin |
| `POST` | `/v1/payments/webhook` | Public; requires `X-Signature` |

`/health`, `/ready`, and `/metrics` are also available without a token.
