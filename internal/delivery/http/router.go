package http

import (
	"net/http"

	"github.com/edamasop/auth/auth"
	"github.com/edamasop/observability/tracing"

	v1 "payment-service/internal/delivery/http/v1"
)

// Options carries everything the HTTP layer needs besides the route handlers.
type Options struct {
	AllowedOrigins []string
	Monitoring     MonitoringDeps
	Auth           *auth.Manager
}

func NewRouter(handlers *Handlers, opts Options) http.Handler {
	mux := http.NewServeMux()
	v1.RegisterPaymentRoutes(mux, handlers.Payment)

	httpStats := newHTTPMetrics()
	registerMonitoring(mux, opts.Monitoring, httpStats)

	// Outermost first: a panic anywhere below is recovered, every response
	// carries a request id, and every request is logged and counted.
	handler := chain(
		mux,
		withRecovery(opts.Monitoring.Log),
		withRequestID,
		withCORS(opts.AllowedOrigins),
		withAccessLog(opts.Monitoring.Log),
		withMetrics(httpStats),
	)
	if opts.Auth != nil {
		handler = opts.Auth.Middleware(isPublicPath, handler)
	}
	// Resolve the route before auth can reject a request. This makes the route
	// available to both access logs and the outer tracing middleware on 401s.
	handler = withRoutePattern(mux)(handler)

	return tracing.HTTPMiddleware("payment-service", handler)
}

func isPublicPath(r *http.Request) bool {
	switch r.URL.Path {
	case "/health", "/ready", "/metrics", "/v1/payments/webhook":
		return true
	default:
		return false
	}
}

func chain(handler http.Handler, middlewares ...func(http.Handler) http.Handler) http.Handler {
	for i := len(middlewares) - 1; i >= 0; i-- {
		handler = middlewares[i](handler)
	}

	return handler
}
