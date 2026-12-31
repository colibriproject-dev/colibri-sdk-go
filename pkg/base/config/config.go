package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/joho/godotenv"
	"golang.org/x/exp/slices"
)

const (
	// Environments
	ENV_ENVIRONMENT string = "ENVIRONMENT"
	ENV_APP_NAME    string = "APP_NAME"
	ENV_APP_TYPE    string = "APP_TYPE"
	ENV_CLOUD       string = "CLOUD"

	ENV_OTEL_EXPORTER_OTLP_ENDPOINT         string = "OTEL_EXPORTER_OTLP_ENDPOINT"
	ENV_OTEL_EXPORTER_OTLP_HEADERS          string = "OTEL_EXPORTER_OTLP_HEADERS"
	ENV_OTEL_EXPORTER_OTLP_METRICS_ENDPOINT string = "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT"

	ENV_OTEL_TRACES_ENABLED             string = "OTEL_TRACES_ENABLED"
	ENV_OTEL_METRICS_ENABLED            string = "OTEL_METRICS_ENABLED"
	ENV_OTEL_METRICS_PROMETHEUS_ENABLED string = "OTEL_METRICS_PROMETHEUS_ENABLED"

	ENV_PORT                  string = "PORT"
	ENV_SQL_DB_MIGRATION      string = "SQL_DB_MIGRATION"
	ENV_CLOUD_HOST            string = "CLOUD_HOST"
	ENV_CLOUD_REGION          string = "CLOUD_REGION"
	ENV_CLOUD_SECRET          string = "CLOUD_SECRET"
	ENV_CLOUD_TOKEN           string = "CLOUD_TOKEN"
	ENV_CLOUD_DISABLE_SSL     string = "CLOUD_DISABLE_SSL" // Deprecated: no effect on aws-sdk-go-v2; the scheme comes from CLOUD_HOST
	ENV_CLOUD_AWS_ROLE_ARN    string = "CLOUD_AWS_ROLE_ARN"
	ENV_CACHE_URI             string = "CACHE_URI"
	ENV_CACHE_PASSWORD        string = "CACHE_PASSWORD"
	ENV_CACHE_TIMEOUT_MS      string = "CACHE_TIMEOUT_MS"
	ENV_SQL_DB_NAME           string = "SQL_DB_NAME"
	ENV_SQL_DB_HOST           string = "SQL_DB_HOST"
	ENV_SQL_DB_PORT           string = "SQL_DB_PORT"
	ENV_SQL_DB_USER           string = "SQL_DB_USER"
	ENV_SQL_DB_PASSWORD       string = "SQL_DB_PASSWORD"
	ENV_SQL_DB_SSL_MODE       string = "SQL_DB_SSL_MODE"
	ENV_SQL_DB_MAX_OPEN_CONNS string = "SQL_DB_MAX_OPEN_CONNS"
	ENV_SQL_DB_MAX_IDLE_CONNS string = "SQL_DB_MAX_IDLE_CONNS"
	ENV_LOG_LEVEL             string = "LOG_LEVEL"
	ENV_COLIBRI_MESSAGING     string = "COLIBRI_MESSAGING"

	ENV_CORS_ALLOW_ORIGINS     string = "CORS_ALLOW_ORIGINS"
	ENV_CORS_ALLOW_METHODS     string = "CORS_ALLOW_METHODS"
	ENV_CORS_ALLOW_HEADERS     string = "CORS_ALLOW_HEADERS"
	ENV_CORS_EXPOSE_HEADERS    string = "CORS_EXPOSE_HEADERS"
	ENV_CORS_ALLOW_CREDENTIALS string = "CORS_ALLOW_CREDENTIALS"
	ENV_CORS_MAX_AGE           string = "CORS_MAX_AGE"

	// Environment values
	ENVIRONMENT_PRODUCTION        string = "production"
	ENVIRONMENT_SANDBOX           string = "sandbox"
	ENVIRONMENT_DEVELOPMENT       string = "development"
	ENVIRONMENT_TEST              string = "test"
	APP_TYPE_SERVICE              string = "service"
	APP_TYPE_SERVERLESS           string = "serverless"
	APP_TYPE_CLI                  string = "cli"
	CLOUD_AWS                     string = "aws"
	CLOUD_GCP                     string = "gcp"
	CLOUD_FIREBASE                string = "firebase"
	CLOUD_NONE                    string = "none"
	MESSAGING_CLOUD_DEFAULT       string = "CLOUD_DEFAULT"
	MESSAGING_RABBITMQ            string = "RABBITMQ"
	SQL_DB_CONNECTION_URI_DEFAULT string = "host=%s port=%s user=%s password=%s dbname=%s application_name='%s' sslmode=%s"
	VERSION                              = "v0.2.10"

	cacheTimeoutDefault int = 500

	// Errors messages
	errorEnvironmentNotConfiguredMsg string = "environment is not configured. Set production, sandbox, development or test"
	errorAppNameNotConfiguredMsg     string = "app name is not configured"
	errorAppTypeNotConfiguredMsg     string = "app type is not configured. Set service, serverless or cli"
	errorCloudNotConfiguredMsg       string = "cloud is not configured. Set aws, azure, gcp, firebase or none"
	errorParsingIntegerMsg           string = "could not parse %s, permitted int value, got %v: %w"
	errorNotPositiveMsg              string = "invalid %s, permitted int value greater than zero, got %d"
	errorParsingBooleanMsg           string = "could not parse %s, permitted 'true' or 'false', got %v: %w"
)

var (
	ENVIRONMENT                = ""
	APP_NAME                   = ""
	APP_TYPE                   = ""
	APP_VERSION                = ""
	WAIT_GROUP_TIMEOUT_SECONDS = 90 // 1.5 minutes

	OTEL_EXPORTER_OTLP_ENDPOINT         = ""
	OTEL_EXPORTER_OTLP_HEADERS          = ""
	OTEL_EXPORTER_OTLP_METRICS_ENDPOINT = ""

	// OTEL_TRACES_ENABLED is a kill switch for the trace signal. Tracing still requires
	// OTEL_EXPORTER_OTLP_ENDPOINT, so leaving it on costs nothing when no collector is set.
	OTEL_TRACES_ENABLED = true
	// OTEL_METRICS_ENABLED is a kill switch for the metric signal, covering both the OTLP
	// and the Prometheus readers.
	OTEL_METRICS_ENABLED = true
	// OTEL_METRICS_PROMETHEUS_ENABLED exposes the metrics on the /metrics route through the
	// Prometheus default registry. Enabled by default, so metrics are scrapable without a
	// collector.
	OTEL_METRICS_PROMETHEUS_ENABLED = true

	PORT = 8080

	CLOUD              = ""
	CLOUD_HOST         = ""
	CLOUD_REGION       = ""
	CLOUD_SECRET       = ""
	CLOUD_TOKEN        = ""
	CLOUD_DISABLE_SSL  = true // Deprecated: read and validated, but no longer applied. See ENV_CLOUD_DISABLE_SSL.
	CLOUD_AWS_ROLE_ARN = ""

	SQL_DB_NAME           = ""
	SQL_DB_CONNECTION_URI = ""
	SQL_DB_MIGRATION      = false
	SQL_DB_MAX_OPEN_CONNS = 10
	SQL_DB_MAX_IDLE_CONNS = 3

	COLIBRI_MESSAGING = MESSAGING_CLOUD_DEFAULT

	CACHE_URI      = ""
	CACHE_PASSWORD = ""
	// CACHE_TIMEOUT_MS limits, in milliseconds, each step of a cache operation: to connect, to
	// wait for a free connection, to write and to read.
	CACHE_TIMEOUT_MS = cacheTimeoutDefault

	CORS_ALLOW_ORIGINS     = "*"
	CORS_ALLOW_METHODS     = "OPTIONS, GET, POST, PUT, PATCH, DELETE"
	CORS_ALLOW_HEADERS     = "Origin, Content-Type, Authorization, X-User-Id, X-Tenant-Id"
	CORS_EXPOSE_HEADERS    = ""
	CORS_ALLOW_CREDENTIALS = false
	CORS_MAX_AGE           = 0
)

// Load loads and validates all environment variables. It's used in app initialization.
func Load() error {
	_ = godotenv.Load()

	ENVIRONMENT = os.Getenv(ENV_ENVIRONMENT)
	if !slices.Contains([]string{ENVIRONMENT_PRODUCTION, ENVIRONMENT_SANDBOX, ENVIRONMENT_DEVELOPMENT, ENVIRONMENT_TEST}, ENVIRONMENT) {
		return errors.New(errorEnvironmentNotConfiguredMsg)
	}

	APP_NAME = os.Getenv(ENV_APP_NAME)
	if APP_NAME == "" {
		return errors.New(errorAppNameNotConfiguredMsg)
	}

	APP_TYPE = os.Getenv(ENV_APP_TYPE)
	if !slices.Contains([]string{APP_TYPE_SERVICE, APP_TYPE_SERVERLESS, APP_TYPE_CLI}, APP_TYPE) {
		return errors.New(errorAppTypeNotConfiguredMsg)
	}

	CLOUD = os.Getenv(ENV_CLOUD)
	if !slices.Contains([]string{CLOUD_AWS, CLOUD_GCP, CLOUD_FIREBASE, CLOUD_NONE}, CLOUD) {
		return errors.New(errorCloudNotConfiguredMsg)
	}

	OTEL_EXPORTER_OTLP_ENDPOINT = os.Getenv(ENV_OTEL_EXPORTER_OTLP_ENDPOINT)
	OTEL_EXPORTER_OTLP_HEADERS = os.Getenv(ENV_OTEL_EXPORTER_OTLP_HEADERS)
	OTEL_EXPORTER_OTLP_METRICS_ENDPOINT = os.Getenv(ENV_OTEL_EXPORTER_OTLP_METRICS_ENDPOINT)

	if err := convertBoolEnv(&OTEL_TRACES_ENABLED, ENV_OTEL_TRACES_ENABLED); err != nil {
		return err
	}

	if err := convertBoolEnv(&OTEL_METRICS_ENABLED, ENV_OTEL_METRICS_ENABLED); err != nil {
		return err
	}

	if err := convertBoolEnv(&OTEL_METRICS_PROMETHEUS_ENABLED, ENV_OTEL_METRICS_PROMETHEUS_ENABLED); err != nil {
		return err
	}

	if err := convertIntEnv(&PORT, ENV_PORT); err != nil {
		return err
	}

	if err := convertIntEnvWithDefault(&WAIT_GROUP_TIMEOUT_SECONDS, "WAIT_GROUP_TIMEOUT_SECONDS", WAIT_GROUP_TIMEOUT_SECONDS); err != nil {
		return err
	}

	if err := convertIntEnv(&SQL_DB_MAX_OPEN_CONNS, ENV_SQL_DB_MAX_OPEN_CONNS); err != nil {
		return err
	}

	if err := convertIntEnv(&SQL_DB_MAX_IDLE_CONNS, ENV_SQL_DB_MAX_IDLE_CONNS); err != nil {
		return err
	}

	if err := convertBoolEnv(&SQL_DB_MIGRATION, ENV_SQL_DB_MIGRATION); err != nil {
		return err
	}

	if err := convertBoolEnv(&CLOUD_DISABLE_SSL, ENV_CLOUD_DISABLE_SSL); err != nil {
		return err
	}

	if messagingEnv := os.Getenv(ENV_COLIBRI_MESSAGING); messagingEnv != "" {
		if messagingEnv != MESSAGING_CLOUD_DEFAULT && messagingEnv != MESSAGING_RABBITMQ {
			return fmt.Errorf("invalid COLIBRI_MESSAGING value: %s. Allowed values: %s, %s", messagingEnv, MESSAGING_CLOUD_DEFAULT, MESSAGING_RABBITMQ)
		}
		COLIBRI_MESSAGING = messagingEnv
	}

	CLOUD_HOST = os.Getenv(ENV_CLOUD_HOST)
	CLOUD_REGION = os.Getenv(ENV_CLOUD_REGION)
	CLOUD_SECRET = os.Getenv(ENV_CLOUD_SECRET)
	CLOUD_TOKEN = os.Getenv(ENV_CLOUD_TOKEN)
	CLOUD_AWS_ROLE_ARN = os.Getenv(ENV_CLOUD_AWS_ROLE_ARN)

	CACHE_URI = os.Getenv(ENV_CACHE_URI)
	CACHE_PASSWORD = os.Getenv(ENV_CACHE_PASSWORD)
	if err := convertIntEnvWithDefault(&CACHE_TIMEOUT_MS, ENV_CACHE_TIMEOUT_MS, cacheTimeoutDefault); err != nil {
		return err
	}
	if CACHE_TIMEOUT_MS <= 0 {
		return fmt.Errorf(errorNotPositiveMsg, ENV_CACHE_TIMEOUT_MS, CACHE_TIMEOUT_MS)
	}

	SQL_DB_NAME = os.Getenv(ENV_SQL_DB_NAME)
	SQL_DB_CONNECTION_URI = fmt.Sprintf(SQL_DB_CONNECTION_URI_DEFAULT,
		os.Getenv(ENV_SQL_DB_HOST),
		os.Getenv(ENV_SQL_DB_PORT),
		os.Getenv(ENV_SQL_DB_USER),
		os.Getenv(ENV_SQL_DB_PASSWORD),
		SQL_DB_NAME,
		APP_NAME,
		os.Getenv(ENV_SQL_DB_SSL_MODE))

	if err := configCors(); err != nil {
		return err
	}

	return nil
}

func configCors() error {
	if v := os.Getenv(ENV_CORS_ALLOW_ORIGINS); v != "" {
		CORS_ALLOW_ORIGINS = v
	}
	if v := os.Getenv(ENV_CORS_ALLOW_METHODS); v != "" {
		CORS_ALLOW_METHODS = v
	}
	if v := os.Getenv(ENV_CORS_ALLOW_HEADERS); v != "" {
		CORS_ALLOW_HEADERS = v
	}
	if v := os.Getenv(ENV_CORS_EXPOSE_HEADERS); v != "" {
		CORS_EXPOSE_HEADERS = v
	}
	if err := convertBoolEnv(&CORS_ALLOW_CREDENTIALS, ENV_CORS_ALLOW_CREDENTIALS); err != nil {
		return err
	}
	if err := convertIntEnvWithDefault(&CORS_MAX_AGE, ENV_CORS_MAX_AGE, CORS_MAX_AGE); err != nil {
		return err
	}
	return nil
}

// convertBoolEnv loads the value of an environment variable, converts it to boolean and insert the result into a pointer.
func convertBoolEnv(env *bool, envName string) error {
	if envString := os.Getenv(envName); envString != "" {
		var err error
		if *env, err = strconv.ParseBool(envString); err != nil {
			return fmt.Errorf(errorParsingBooleanMsg, envName, envString, err)
		}
	}
	return nil
}

// convertIntEnv loads the value of an environment variable, converts it to interger and insert the result into a pointer.
func convertIntEnv(env *int, envName string) error {
	if envString := os.Getenv(envName); envString != "" {
		var err error
		if *env, err = strconv.Atoi(envString); err != nil {
			return fmt.Errorf(errorParsingIntegerMsg, envName, envString, err)
		}
	}
	return nil
}

// convertIntEnvWithDefault loads the value of an environment variable, converts it to interger and insert the result into a pointer.
func convertIntEnvWithDefault(env *int, envName string, fallback int) error {
	envString := getEnvWithDefault(envName, fallback)
	var err error
	if *env, err = strconv.Atoi(envString); err != nil {
		return fmt.Errorf(errorParsingIntegerMsg, envName, envString, err)
	}
	return nil
}

// getEnvWithDefault loads the value of an environment variable.
func getEnvWithDefault(key string, defaultValue int) string {
	value, exists := os.LookupEnv(key)
	if !exists || value == "" {
		return fmt.Sprintf("%v", defaultValue)
	}
	return value
}

// IsProductionEnvironment returns true if the current environment is production.
func IsProductionEnvironment() bool {
	return ENVIRONMENT == ENVIRONMENT_PRODUCTION
}

// IsSandboxEnvironment returns true if the current environment is sandbox.
func IsSandboxEnvironment() bool {
	return ENVIRONMENT == ENVIRONMENT_SANDBOX
}

// IsDevelopmentEnvironment returns true if the current environment is development.
func IsDevelopmentEnvironment() bool {
	return ENVIRONMENT == ENVIRONMENT_DEVELOPMENT
}

// IsTestEnvironment returns true if the current environment is test.
func IsTestEnvironment() bool {
	return ENVIRONMENT == ENVIRONMENT_TEST
}

// IsCloudEnvironment returns true if the current cloud provider is configured.
func IsCloudEnvironment() bool {
	return IsProductionEnvironment() || IsSandboxEnvironment()
}

// IsLocalEnvironment returns true if no cloud provider is configured.
func IsLocalEnvironment() bool {
	return IsDevelopmentEnvironment() || IsTestEnvironment()
}
