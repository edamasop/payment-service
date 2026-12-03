package v1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/edamasop/auth/auth"
	"payment-service/internal/idempotency"
	"payment-service/internal/schema"
)

type paymentServiceStub struct{ calls int }

func (s *paymentServiceStub) InitializePayment(_ context.Context, orderID, customerID int64, _ bool) (*schema.PaymentResult, error) {
	s.calls++
	return &schema.PaymentResult{PaymentID: 5, OrderID: orderID, CustomerID: customerID, Status: "PENDING"}, nil
}
func (*paymentServiceStub) Refund(context.Context, int64, int64, bool) (*schema.PaymentResult, error) {
	return nil, nil
}
func (*paymentServiceStub) ProcessWebhook(context.Context, schema.WebhookParams) error { return nil }
func (*paymentServiceStub) GetStatusByOrderID(context.Context, string) (*schema.PaymentStatusInfo, error) {
	return nil, nil
}

type idemEntry struct {
	status int
	hash   string
	body   []byte
}
type idempotencyStoreStub struct{ values map[string]idemEntry }

func newIdempotencyStoreStub() *idempotencyStoreStub {
	return &idempotencyStoreStub{values: make(map[string]idemEntry)}
}
func (s *idempotencyStoreStub) Execute(ctx context.Context, ownerID int64, key, hash string, action func(context.Context) (int, []byte, error)) (int, []byte, bool, error) {
	mapKey := strings.Join([]string{strconv.FormatInt(ownerID, 10), key}, ":")
	entry, ok := s.values[mapKey]
	if ok {
		if entry.hash != hash {
			return 0, nil, false, idempotency.ErrKeyConflict
		}
		return entry.status, entry.body, true, nil
	}
	status, body, err := action(ctx)
	if err != nil {
		return 0, nil, false, err
	}
	s.values[mapKey] = idemEntry{status: status, hash: hash, body: body}
	return status, body, false, nil
}

func TestCreateIdempotencyKeyReplaysAndRejectsDifferentRequest(t *testing.T) {
	service := &paymentServiceStub{}
	handler := NewPaymentHandler(service, "secret", newIdempotencyStoreStub())
	request := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/payments", strings.NewReader(body))
		r.Header.Set("Idempotency-Key", "payment-once")
		r = r.WithContext(auth.WithClaims(r.Context(), &auth.Claims{UserID: 42, Role: auth.RoleCustomer}))
		w := httptest.NewRecorder()
		handler.Create(w, r)
		return w
	}

	first := request(`{"order_id":9}`)
	if first.Code != http.StatusCreated {
		t.Fatalf("first status = %d, want %d: %s", first.Code, http.StatusCreated, first.Body.String())
	}
	replay := request(`{"order_id":9}`)
	if replay.Code != http.StatusCreated || replay.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay = status %d, header %q", replay.Code, replay.Header().Get("Idempotent-Replayed"))
	}
	if service.calls != 1 {
		t.Fatalf("InitializePayment calls = %d, want 1", service.calls)
	}
	conflict := request(`{"order_id":10}`)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("different request status = %d, want %d", conflict.Code, http.StatusConflict)
	}
}
