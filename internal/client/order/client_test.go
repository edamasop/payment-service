package orderclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

type stubResponse struct {
	status int
	body   string
}

func TestClientGet(t *testing.T) {
	tests := []struct {
		name      string
		responses []stubResponse
		retries   int
		orderID   int64
		wantID    int64
		wantErrIs error
		wantErr   bool
		wantCalls int
	}{
		{
			name: "valid order",
			responses: []stubResponse{{
				status: http.StatusOK,
				body:   `{"id":42,"customer_id":7,"status":"CREATED","total_amount":"1500.00","currency":"KZT"}`,
			}},
			orderID:   42,
			wantID:    42,
			wantCalls: 1,
		},
		{
			name: "not found is not retried",
			responses: []stubResponse{{
				status: http.StatusNotFound,
				body:   `{"error":"order not found"}`,
			}},
			retries:   3,
			orderID:   42,
			wantErrIs: ErrNotFound,
			wantCalls: 1,
		},
		{
			name: "server error is retried",
			responses: []stubResponse{
				{status: http.StatusInternalServerError, body: `boom`},
				{status: http.StatusOK, body: `{"id":42,"customer_id":7,"status":"CREATED","total_amount":"1","currency":"KZT"}`},
			},
			retries:   1,
			orderID:   42,
			wantID:    42,
			wantCalls: 2,
		},
		{
			name: "wrong id is rejected",
			responses: []stubResponse{{
				status: http.StatusOK,
				body:   `{"id":99,"customer_id":7,"status":"CREATED","total_amount":"1","currency":"KZT"}`,
			}},
			orderID:   42,
			wantErr:   true,
			wantCalls: 1,
		},
		{
			name: "malformed body is rejected",
			responses: []stubResponse{{
				status: http.StatusOK,
				body:   `{not-json`,
			}},
			orderID:   42,
			wantErr:   true,
			wantCalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				response := tt.responses[calls]
				calls++

				w.WriteHeader(response.status)
				_, _ = fmt.Fprint(w, response.body)
			}))
			defer server.Close()

			client := New(Config{
				BaseURL: server.URL,
				Timeout: time.Second,
				Retries: tt.retries,
				Backoff: time.Millisecond,
			}, logrus.NewEntry(logrus.New()))

			order, err := client.Get(context.Background(), tt.orderID)

			if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
				t.Fatalf("expected %v, got %v", tt.wantErrIs, err)
			}
			if tt.wantErr && err == nil {
				t.Fatal("expected an error, got nil")
			}
			if tt.wantID != 0 && (order == nil || order.ID != tt.wantID) {
				t.Fatalf("expected order id %d, got %#v", tt.wantID, order)
			}
			if calls != tt.wantCalls {
				t.Fatalf("expected %d calls, got %d", tt.wantCalls, calls)
			}
		})
	}
}

func TestClientCircuitBreaker(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := New(Config{
		BaseURL:          server.URL,
		Timeout:          time.Second,
		Retries:          0,
		Backoff:          time.Millisecond,
		FailureThreshold: 1,
		OpenTimeout:      time.Hour,
	}, logrus.NewEntry(logrus.New()))

	if _, err := client.Get(context.Background(), 42); err == nil {
		t.Fatal("expected first call to fail")
	}
	if _, err := client.Get(context.Background(), 42); err == nil {
		t.Fatal("expected open circuit to fail")
	}
	if calls != 1 {
		t.Fatalf("open circuit should not call the server again, calls=%d", calls)
	}
}

func TestClientCircuitBreakerUsesDefaultSettings(t *testing.T) {
	client := New(Config{BaseURL: "http://orders"}, logrus.NewEntry(logrus.New()))
	if client.failureThreshold != 5 {
		t.Fatalf("default failure threshold = %d, want 5", client.failureThreshold)
	}
	if client.openTimeout != 5*time.Second {
		t.Fatalf("default open timeout = %s, want 5s", client.openTimeout)
	}
}
