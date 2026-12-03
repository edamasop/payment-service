package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	log "github.com/sirupsen/logrus"
)

// Config holds all environment-based configuration for the application
type Config struct {
	Port           string
	Loglevel       string // info, debug, warn, error, fatal, trace
	Environment    string
	AllowedOrigins []string

	//RedisAddr string
	//RedisPass string

	KafkaBrokers       []string // Parsed from comma-separated string
	KafkaProducerTopic string

	// OpenTelemetry / Tempo
	// TracingEndpoint is the OTLP gRPC address; empty disables export.
	TracingEndpoint string

	// LokiURL is the Loki base URL; empty disables log shipping.
	LokiURL string

	// AuthJWTSecret verifies bearer tokens issued by auth-service.
	AuthJWTSecret string

	// PostgreSQL Configuration
	PostgresDSN string // Full connection string: postgres://user:pass@host:5432/dbname

	PaymentGatewayURL string
	// PaymentWebhookURL is what we hand to the gateway as the callback target.
	// It must be reachable from the gateway, not from the browser.
	PaymentWebhookURL string
	// PaymentWebhookSecret is the shared HMAC-SHA256 key used to verify
	// gateway callbacks.
	PaymentWebhookSecret string

	// OrderServiceURL is used to read the authoritative order before a charge.
	OrderServiceURL     string
	OrderServiceTimeout time.Duration
	OrderServiceRetries int
	OrderServiceBackoff time.Duration
}

// getEnv checks if an environment variable exists, otherwise returns a default value
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// getEnvAsSlice reads an environment variable and splits it into a slice based on a separator
func getEnvDuration(key string, defaultValue time.Duration) time.Duration {
	raw := os.Getenv(key)
	if raw == "" {
		return defaultValue
	}

	value, err := time.ParseDuration(raw)
	if err != nil {
		log.WithError(err).WithField("key", key).Warn("invalid duration; using default")
		return defaultValue
	}

	return value
}

func getEnvInt(key string, defaultValue int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return defaultValue
	}

	value, err := strconv.Atoi(raw)
	if err != nil {
		log.WithError(err).WithField("key", key).Warn("invalid integer; using default")
		return defaultValue
	}

	return value
}

func getEnvAsSlice(key string, defaultValue []string, sep string) []string {
	valStr := getEnv(key, "")
	if valStr == "" {
		return defaultValue
	}

	// Split the string by the separator (e.g., ",")
	items := strings.Split(valStr, sep)

	// Clean up whitespace for each element
	for i := range items {
		items[i] = strings.TrimSpace(items[i])
	}

	return items
}

// Validate fails fast on a configuration that cannot possibly work, instead of
// failing on the first request or the first webhook.
func (c *Config) Validate() error {
	var problems []string

	if strings.TrimSpace(c.PostgresDSN) == "" {
		problems = append(problems, "POSTGRES_DSN is required")
	}
	if len(c.KafkaBrokers) == 0 {
		problems = append(problems, "KAFKA_BROKERS is required")
	}
	if c.KafkaProducerTopic == "" {
		problems = append(problems, "KAFKA_PRODUCER_TOPIC is required")
	}
	if c.Port == "" {
		problems = append(problems, "PORT is required")
	}
	if strings.TrimSpace(c.AuthJWTSecret) == "" {
		problems = append(problems, "AUTH_JWT_SECRET is required")
	}
	if c.PaymentGatewayURL == "" {
		problems = append(problems, "PAYMENT_GATEWAY_URL is required")
	}
	if c.PaymentWebhookURL == "" {
		problems = append(problems, "PAYMENT_WEBHOOK_URL is required")
	}
	if c.PaymentWebhookSecret == "" {
		problems = append(problems, "PAYMENT_WEBHOOK_SECRET is required")
	}
	if strings.TrimSpace(c.OrderServiceURL) == "" {
		problems = append(problems, "ORDER_SERVICE_URL is required")
	}

	if len(problems) > 0 {
		return fmt.Errorf("invalid configuration: %s", strings.Join(problems, "; "))
	}

	return nil
}

// Load initializes the configuration by loading .env and mapping environment variables
func Load() *Config {
	// Attempt to load .env file; if it fails, assume we are using system env variables
	if err := godotenv.Load(); err != nil {
		log.Debug("No .env file found, running from OS environment")
	} else {
		log.Debug(".env file successfully loaded")
	}

	port := getEnv("PORT", "8083")

	return &Config{
		// Basic Server Settings
		Environment:    getEnv("ENVIRONMENT", "dev.default"),
		Port:           port,
		Loglevel:       getEnv("LOGLEVEL", "info"),
		AllowedOrigins: getEnvAsSlice("ALLOWED_ORIGINS", []string{"*"}, ","),

		// Redis Configuration
		//RedisAddr: getEnv("REDIS_ADDR", "localhost:6379"),
		//RedisPass: getEnv("REDIS_PASS", ""),

		// Kafka Configuration
		KafkaBrokers:       getEnvAsSlice("KAFKA_BROKERS", []string{"localhost:9092"}, ","),
		KafkaProducerTopic: getEnv("KAFKA_PRODUCER_TOPIC", "payment-service"),

		// PostgreSQL Configuration
		// Format: host=localhost user=user password=pass dbname=file_db port=5432 sslmode=disable
		PostgresDSN: getEnv("POSTGRES_DSN", "host=localhost user=postgres password=postgres dbname=file_db port=5432 sslmode=disable"),

		TracingEndpoint: getEnv("OTEL_EXPORTER_OTLP_ENDPOINT", ""),
		LokiURL:         getEnv("LOKI_URL", ""),
		AuthJWTSecret:   getEnv("AUTH_JWT_SECRET", "dev-jwt-secret-change-me"),

		PaymentGatewayURL: getEnv("PAYMENT_GATEWAY_URL", "http://localhost:8082/v1/charges"),
		// The gateway has to call us back; localhost is correct for a local
		// run and wrong inside Docker, where this must be the service name.
		PaymentWebhookURL:    getEnv("PAYMENT_WEBHOOK_URL", fmt.Sprintf("http://localhost:%s/v1/payments/webhook", port)),
		PaymentWebhookSecret: getEnv("PAYMENT_WEBHOOK_SECRET", ""),

		OrderServiceURL:     getEnv("ORDER_SERVICE_URL", "http://localhost:8080"),
		OrderServiceTimeout: getEnvDuration("ORDER_SERVICE_TIMEOUT", 3*time.Second),
		OrderServiceRetries: getEnvInt("ORDER_SERVICE_RETRIES", 2),
		OrderServiceBackoff: getEnvDuration("ORDER_SERVICE_BACKOFF", 200*time.Millisecond),
	}
}
