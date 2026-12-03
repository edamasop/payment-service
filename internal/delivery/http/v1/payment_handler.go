package v1

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/edamasop/auth/auth"

	"payment-service/internal/idempotency"
	"payment-service/internal/schema"
	"payment-service/internal/service"
)

const maxRequestBodyLen = 1 << 20 // 1 MiB

type PaymentHandler struct {
	paymentService service.Payment
	webhookSecret  []byte
	idempotency    IdempotencyStore
}

type IdempotencyStore interface {
	Execute(ctx context.Context, ownerID int64, key, requestHash string, action func(context.Context) (int, []byte, error)) (status int, response []byte, replayed bool, err error)
}

// NewPaymentHandler takes the HMAC key from configuration: a secret compiled
// into the binary is the same secret in every environment and in the repo.
func NewPaymentHandler(paymentService service.Payment, webhookSecret string, idempotency IdempotencyStore) *PaymentHandler {
	return &PaymentHandler{
		paymentService: paymentService,
		webhookSecret:  []byte(webhookSecret),
		idempotency:    idempotency,
	}
}

func (h *PaymentHandler) Create(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}

	var req schema.CreatePayment
	if !decodeJSON(w, r, &req) {
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key != "" {
		if len(key) > 255 {
			writeError(w, http.StatusBadRequest, "Idempotency-Key must be at most 255 characters")
			return
		}
		requestBody, _ := json.Marshal(req)
		requestHash := fmt.Sprintf("%x", sha256.Sum256(requestBody))
		if h.idempotency != nil {
			status, body, replayed, err := h.idempotency.Execute(r.Context(), claims.UserID, key, requestHash, func(ctx context.Context) (int, []byte, error) {
				res, err := h.paymentService.InitializePayment(ctx, req.OrderID, claims.UserID, claims.Role == auth.RoleAdmin)
				if err != nil {
					return 0, nil, err
				}
				body, err := json.Marshal(res)
				if err != nil {
					return 0, nil, err
				}
				return http.StatusCreated, body, nil
			})
			if errors.Is(err, idempotency.ErrKeyConflict) {
				writeError(w, http.StatusConflict, "Idempotency-Key was already used with a different request")
				return
			}
			if err != nil {
				h.writeServiceError(w, err)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if replayed {
				w.Header().Set("Idempotent-Replayed", "true")
			}
			w.WriteHeader(status)
			_, _ = w.Write(body)
			return
		}
	}

	res, err := h.paymentService.InitializePayment(r.Context(), req.OrderID, claims.UserID, claims.Role == auth.RoleAdmin)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, res)
}

// Get returns the payment status of one order, which is what a frontend polls
// after the user returns from the gateway's checkout page.
func (h *PaymentHandler) Get(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}

	status, err := h.paymentService.GetStatusByOrderID(r.Context(), r.PathValue("order_id"))
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	if claims.Role != auth.RoleAdmin && status.CustomerID != claims.UserID {
		writeError(w, http.StatusNotFound, "payment not found")
		return
	}

	writeJSON(w, http.StatusOK, status)
}

// List is not implemented yet.
func (h *PaymentHandler) Refund(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}

	orderID, err := strconv.ParseInt(r.PathValue("order_id"), 10, 64)
	if err != nil || orderID <= 0 {
		writeError(w, http.StatusBadRequest, "order_id must be a positive integer")
		return
	}

	result, err := h.paymentService.Refund(r.Context(), orderID, claims.UserID, claims.Role == auth.RoleAdmin)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, result)
}

func (h *PaymentHandler) List(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotImplemented, "payment listing is not implemented yet")
}

func (h *PaymentHandler) Webhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBodyLen))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// The signature covers the exact bytes the gateway signed, so the body is
	// read once and verified before any decoding happens.
	mac := hmac.New(sha256.New, h.webhookSecret)
	mac.Write(body)
	expectedSignature := hex.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(r.Header.Get("X-Signature")), []byte(expectedSignature)) {
		writeError(w, http.StatusUnauthorized, "signatures do not match")
		return
	}

	var params schema.WebhookParams
	if err := json.Unmarshal(body, &params); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := h.paymentService.ProcessWebhook(r.Context(), params); err != nil {
		h.writeServiceError(w, err)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *PaymentHandler) writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidArgument), errors.Is(err, service.ErrUnsupportedStatus):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrPaymentNotFound), errors.Is(err, service.ErrOrderNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrOrderNotPayable), errors.Is(err, service.ErrPaymentNotRefundable):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, service.ErrOrderServiceUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, service.ErrForbidden):
		writeError(w, http.StatusForbidden, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyLen)

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return false
	}

	return true
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
