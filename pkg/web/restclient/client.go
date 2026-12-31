package restclient

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/logging"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring"
	"github.com/mercari/go-circuitbreaker"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

const (
	timeoutDefault           uint   = 1
	circuitBreakerMsg        string = "[%s] state changed: old [%s] -> new [%s]"
	errServiceNotAvailable   string = "service not available"
	errResponseWithEmptyBody string = "response returned with empty body and %d status code"
)

// RestClient struct with http client and circuit breaker
// name: Represents the name of the REST client.
// baseURL: Holds the base URL of the REST client.
// retries: Specifies the number of retries after a failed first attempt.
// retrySleep: Indicates the time to sleep between retries.
// propagateAuthContext: Whether the authentication context is sent in the headers of the requests.
// client: Is a pointer to an http.Client for making HTTP requests.
// cb: Points to a circuitbreaker.CircuitBreaker for managing circuit breaking behavior in the REST client.
type RestClient struct {
	name                 string
	baseURL              string
	retries              uint8
	retrySleep           uint
	propagateAuthContext bool
	client               *http.Client
	cb                   *circuitbreaker.CircuitBreaker
}

// NewRestClient creates a new REST client based on the provided configuration.
//
// config: A pointer to RestClientConfig containing the configuration details for the REST client.
// Returns a pointer to RestClient.
func NewRestClient(config *RestClientConfig) *RestClient {
	if config == nil {
		return nil
	}

	if config.Timeout == 0 {
		config.Timeout = timeoutDefault
	}

	client := &http.Client{
		Timeout:       time.Duration(config.Timeout) * time.Second,
		Transport:     getTransport(config),
		CheckRedirect: newCheckRedirect(config.PropagateAuthContext),
	}

	return &RestClient{
		name:                 config.Name,
		baseURL:              config.BaseURL,
		retries:              config.Retries,
		retrySleep:           config.RetrySleepInSeconds,
		propagateAuthContext: config.PropagateAuthContext,
		client:               client,
		cb: circuitbreaker.New(
			circuitbreaker.WithOpenTimeout(time.Second*10),
			circuitbreaker.WithTripFunc(circuitbreaker.NewTripFuncConsecutiveFailures(5)),
			circuitbreaker.WithOnStateChangeHookFn(func(oldState, newState circuitbreaker.State) {
				logging.
					Info(context.Background()).
					Msgf(circuitBreakerMsg, config.Name, string(oldState), string(newState))
			}),
		),
	}
}

// getTransport returns a new http.RoundTripper based on the provided configuration.
//
// config: A pointer to RestClientConfig containing the configuration details for the REST client.
// Returns a pointer to http.RoundTripper.
func getTransport(config *RestClientConfig) http.RoundTripper {
	transport := &http.Transport{
		MaxIdleConns: 0,
	}

	if config.ProxyURL != "" {
		proxyURL, err := url.Parse(config.ProxyURL)
		if err == nil {
			transport.Proxy = http.ProxyURL(proxyURL)
		}
	}

	// otelhttp emits both client spans and client metrics, so either signal justifies it.
	if monitoring.UseTracing() || monitoring.UseMetrics() {
		return otelhttp.NewTransport(transport)
	}

	return transport
}
