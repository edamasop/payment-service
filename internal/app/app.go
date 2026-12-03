package app

import (
	"context"
	"errors"
	"net/http"
	orderclient "payment-service/internal/client/order"
	"payment-service/internal/config"
	delivery "payment-service/internal/delivery/http"
	"payment-service/internal/repository"
	"payment-service/internal/server"
	"payment-service/internal/service"

	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/edamasop/auth/auth"
	"github.com/edamasop/messaging"
	lokilog "github.com/edamasop/observability/logging"
	"github.com/edamasop/observability/tracing"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sirupsen/logrus"
)

func Run() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	cfg := config.Load()

	log := logrus.New()
	log.SetOutput(os.Stdout)

	if err := cfg.Validate(); err != nil {
		log.Fatalf("Invalid configuration: %v", err)
	}

	entry := logrus.NewEntry(log)
	startedAt := time.Now()

	// Logs go to stdout as before; the hook adds a best-effort copy to Loki so
	// one request can be followed across services and linked from Tempo.
	if cfg.LokiURL != "" {
		lokiHook := lokilog.NewLokiHook(cfg.LokiURL, "payment-service")
		log.AddHook(lokiHook)
		defer lokiHook.Close()
		log.WithField("url", cfg.LokiURL).Info("loki log shipping enabled")
	}

	// Tracing is best-effort: an unreachable Tempo must not keep the service
	// from starting, so initialization errors are logged and ignored.
	shutdownTracing, traceErr := tracing.Init(ctx, tracing.Config{
		ServiceName: "payment-service",
		Endpoint:    cfg.TracingEndpoint,
		Environment: cfg.Environment,
	})
	if traceErr != nil {
		log.WithError(traceErr).Warn("tracing initialization failed; continuing without traces")
	} else {
		defer func() {
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer shutdownCancel()
			if err := shutdownTracing(shutdownCtx); err != nil {
				log.WithError(err).Warn("tracer shutdown failed")
			}
		}()
		if cfg.TracingEndpoint != "" {
			log.WithField("endpoint", cfg.TracingEndpoint).Info("tracing enabled")
		}
	}

	// 1. Initialize PostgreSQL
	poolConfig, err := pgxpool.ParseConfig(cfg.PostgresDSN)
	if err != nil {
		log.Fatalf("Invalid PostgreSQL DSN: %v", err)
	}
	poolConfig.ConnConfig.Tracer = tracing.NewPGXTracer()

	dbPool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		log.Fatalf("Unable to connect to PostgreSQL: %v", err)
	}
	defer dbPool.Close()

	if err := dbPool.Ping(ctx); err != nil {
		log.Fatalf("PostgreSQL ping failed: %v", err)
	}
	log.Info("Successfully connected to PostgreSQL")

	repositories := repository.NewRepositories(dbPool)

	// Payment initiation is a command endpoint, not an event handler: the
	// client explicitly calls POST /v1/payments. To validate the request,
	// payment-service reads the authoritative order from order-service.
	authManager := auth.NewManager(cfg.AuthJWTSecret, 24*time.Hour)
	// Internal read of order-service uses a short-lived admin token: the
	// payment service has no end-user token when it validates an order.
	serviceToken, err := authManager.Issue(1, "payment-service", auth.RoleAdmin)
	if err != nil {
		log.Fatalf("issue service token: %v", err)
	}

	orderClient := orderclient.New(orderclient.Config{
		BaseURL:   cfg.OrderServiceURL,
		Timeout:   cfg.OrderServiceTimeout,
		Retries:   cfg.OrderServiceRetries,
		Backoff:   cfg.OrderServiceBackoff,
		AuthToken: serviceToken,
	}, entry)

	services := service.NewServices(cfg, repositories, orderClient, log)

	// 2. Publish payment events through the transactional outbox.
	producer, err := messaging.NewKafkaProducer(messaging.ProducerConfig{
		BootstrapServers:       strings.Join(cfg.KafkaBrokers, ","),
		Topic:                  cfg.KafkaProducerTopic,
		EnableLogging:          false,
		LogOutput:              os.Stdout,
		ErrOutput:              os.Stderr,
		MaxAttempts:            3,
		AllowAutoTopicCreation: true,
	})
	if err != nil {
		log.Fatalf("Failed to initialize Kafka producer: %v", err)
	}

	log.Info("Successfully connected to Kafka producer")

	outboxPoller := service.NewOutboxPoller(repositories.Outbox, producer, entry)
	outboxPoller.Start(ctx)

	handlerChain := delivery.NewRouter(delivery.NewHandlers(services, cfg.PaymentWebhookSecret, repositories.Idempotency), delivery.Options{
		AllowedOrigins: cfg.AllowedOrigins,
		Auth:           authManager,
		Monitoring: delivery.MonitoringDeps{
			Service:  "payment-service",
			DB:       dbPool,
			DBStats:  dbPool,
			Producer: producer,
			Outbox:   outboxPoller,
			Log:      entry,
			Started:  startedAt,
		},
	})

	svr, err := server.NewServer(cfg, handlerChain)
	if err != nil {
		log.Fatalf("Unable to init svr: %v", err)
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Info("Successfully started server on port: ", cfg.Port)
		serverErr <- svr.Run()
	}()

	select {
	case <-ctx.Done():
		log.Info("Shutting down signal received...")
	case err := <-serverErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.WithError(err).Error("HTTP server stopped unexpectedly")
		}
	}

	// Stop the background loops before the resources they use are closed.
	// cancel() also covers the "server failed" path, where the signal context
	// is still alive.
	cancel()

	// 1. Stop accepting new requests and let in-flight ones finish. A fresh
	// context is required: the signal context is already cancelled, so passing
	// it here would abort the drain immediately.
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()
	if err := svr.Shutdown(shutdownCtx); err != nil {
		log.WithError(err).Error("graceful HTTP shutdown failed")
	}

	// 2. Let the poller finish the batch it is currently publishing.
	outboxPoller.Wait()

	// 3. Flush the producer.
	if err := producer.Close(); err != nil {
		log.WithError(err).Error("failed to close Kafka producer")
	}

	log.Info("shutdown complete")
}
