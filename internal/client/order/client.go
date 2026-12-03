// Package orderclient is the synchronous read model payment-service uses to
// validate an order before charging it. The client is deliberately small,
// transport-only, and fully configured from payment-service's config.
package orderclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/edamasop/observability/tracing"
	"github.com/sirupsen/logrus"

	"payment-service/internal/schema"
)

const maxResponseBody = 1 << 20 // 1 MiB

var (
	// ErrNotFound means order-service answered 404 for the requested order.
	ErrNotFound = errors.New("order not found")
	// ErrUnavailable means order-service could not be reached or kept failing.
	ErrUnavailable = errors.New("order service unavailable")
)

// Config is intentionally explicit: URL, timeout, retry count and backoff are
// all environment-driven, so the dependency behaves predictably in local,
// Docker and lab environments.
type Config struct {
	BaseURL          string
	Timeout          time.Duration
	Retries          int
	Backoff          time.Duration
	AuthToken        string
	FailureThreshold int
	OpenTimeout      time.Duration
}

type Client struct {
	baseURL   string
	http      *http.Client
	retries   int
	backoff   time.Duration
	authToken string
	log       *logrus.Entry

	mu               sync.Mutex
	failures         int
	failureThreshold int
	openTimeout      time.Duration
	openUntil        time.Time
}

func New(cfg Config, log *logrus.Entry) *Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}

	retries := cfg.Retries
	if retries < 0 {
		retries = 0
	}

	backoff := cfg.Backoff
	if backoff <= 0 {
		backoff = 200 * time.Millisecond
	}
	failureThreshold := cfg.FailureThreshold
	if failureThreshold <= 0 {
		failureThreshold = 5
	}
	openTimeout := cfg.OpenTimeout
	if openTimeout <= 0 {
		openTimeout = 5 * time.Second
	}

	return &Client{
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
		http: &http.Client{
			Timeout:   timeout,
			Transport: tracing.HTTPTransport(nil),
		},
		retries:          retries,
		backoff:          backoff,
		authToken:        cfg.AuthToken,
		failureThreshold: failureThreshold,
		openTimeout:      openTimeout,
		log:              log.WithField("client", "order-service"),
	}
}

// Get returns the authoritative order snapshot. Network errors and 5xx
// responses are retried; 404 and other 4xx responses are returned immediately.
func (c *Client) Get(ctx context.Context, orderID int64) (*schema.OrderSnapshot, error) {
	if orderID <= 0 {
		return nil, fmt.Errorf("order id must be positive")
	}

	if c.breakerOpen() {
		return nil, fmt.Errorf("%w: circuit breaker is open", ErrUnavailable)
	}

	var lastErr error

	for attempt := 0; attempt <= c.retries; attempt++ {
		if attempt > 0 {
			c.log.WithError(lastErr).WithFields(logrus.Fields{
				"order_id": orderID,
				"attempt":  attempt,
			}).Warn("retrying order lookup")

			timer := time.NewTimer(c.backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}

		order, retryable, err := c.get(ctx, orderID)
		if err == nil {
			c.recordSuccess()
			return order, nil
		}
		if !retryable {
			return nil, err
		}

		lastErr = err
	}

	c.recordFailure()
	return nil, fmt.Errorf("%w: %v", ErrUnavailable, lastErr)
}

func (c *Client) breakerOpen() bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	return !c.openUntil.IsZero() && time.Now().Before(c.openUntil)
}

func (c *Client) recordSuccess() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures = 0
	c.openUntil = time.Time{}
}

func (c *Client) recordFailure() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures++
	if c.failures >= c.failureThreshold {
		c.openUntil = time.Now().Add(c.openTimeout)
		c.failures = 0
	}
}

func (c *Client) get(ctx context.Context, orderID int64) (*schema.OrderSnapshot, bool, error) {
	url := fmt.Sprintf("%s/v1/orders/%d", c.baseURL, orderID)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, fmt.Errorf("build order request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	if c.authToken != "" {
		request.Header.Set("Authorization", "Bearer "+c.authToken)
	}

	response, err := c.http.Do(request)
	if err != nil {
		return nil, true, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer response.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxResponseBody))
	if readErr != nil {
		return nil, true, fmt.Errorf("read order response: %w", readErr)
	}

	switch {
	case response.StatusCode == http.StatusNotFound:
		return nil, false, ErrNotFound
	case response.StatusCode >= http.StatusInternalServerError:
		return nil, true, fmt.Errorf("%w: status %s: %s", ErrUnavailable, response.Status, strings.TrimSpace(string(body)))
	case response.StatusCode != http.StatusOK:
		return nil, false, fmt.Errorf("order service returned %s: %s", response.Status, strings.TrimSpace(string(body)))
	}

	var order schema.OrderSnapshot
	if err := json.Unmarshal(body, &order); err != nil {
		return nil, false, fmt.Errorf("decode order response: %w", err)
	}
	if order.ID != orderID {
		return nil, false, fmt.Errorf("order service returned id %d for requested id %d", order.ID, orderID)
	}

	return &order, false, nil
}
