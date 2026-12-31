package restclient

// RestClientConfig contains the configuration for a REST client
// Name: The name of the REST client
// BaseURL: The base URL for the REST client
// Timeout: The timeout for requests in seconds
// Retries: The number of extra attempts after a failed request, see the retry policy below
// RetrySleepInSeconds: The time to wait between attempts in seconds
// ProxyURL: The URL of the proxy server to use for requests (e.g., "http://proxy.example.com:8080")
// PropagateAuthContext: Whether to send the authentication context, see below
// CircuitBreakerResetInSeconds: The interval to restart the count of failures, see the circuit
// breaker below. 0, the default, disables it
//
// Retry policy: only GET, HEAD, OPTIONS and TRACE requests are retried, and only after a
// transport error (such as a timeout or a refused connection, even while reading the response
// body) or a 408, 429, 500, 502, 503 or 504 status code. A complete response with an invalid
// body is not retried, and neither are errors that every attempt would repeat: an invalid URL or
// header, a rejected certificate, HTTPS to an HTTP port and too many redirects. Other methods and multipart requests are always sent once, because
// repeating them could duplicate an operation or send a file that was already consumed.
// Retries stop when the request context ends or the circuit breaker opens. Each attempt has
// its own Timeout, so a call can take up to (Retries+1)*Timeout + Retries*RetrySleepInSeconds.
// Retries multiply along a chain of services: with Retries 2 in two of them, one call can become
// 9 in the last one, so prefer to retry in a single layer.
//
// Circuit breaker: 5 consecutive failures open it, and calls then fail with "service not
// available", without reaching the server, for 10 seconds. A failure is an attempt that ends in
// a 5xx status code or without a valid response. A 4xx is not one, 408 and 429 included, and
// neither is a request that is never sent because its URL, method, header or body is invalid, or
// an attempt interrupted because the request context ended. The count is shared by every call of
// the client, and each retry adds to it. A success or a 4xx restarts it, and the time between the
// failures does not matter, unless CircuitBreakerResetInSeconds is set: the count then also
// restarts at each interval, even in the middle of a sequence of failures. Use a value well above
// the time that 5 consecutive failures take, with their Timeout and RetrySleepInSeconds, otherwise
// a service that hangs may never open the circuit breaker.
//
// Authentication context: with PropagateAuthContext, the tenant and user of the
// security.AuthenticationContext in the request context are sent in the X-Tenant-Id and
// X-User-Id headers. It is off by default: turn it on only for internal services, never for
// third-party APIs. Empty values are not sent, a header set in Request.Headers takes precedence,
// even if empty, and both headers are removed when a redirect leaves the original host and port.
//
// Cache: Request.Cache shares its entry between tenants and users, with PropagateAuthContext too.
// If the response depends on them, create it with PerTenant or PerUser. The ids come from
// Request.Headers or, without them, from the authentication context; if the required one is
// missing, the request is sent without using the cache.
// It is also shared between requests, whatever their method, path, query and body: to use one
// cache for several of them, create it with PerRequest. Request.DelCache then removes the entry of
// a request. Headers are not part of the entry, and multipart requests do not use such a cache.
// Any method can be answered by the cache, and a POST or DELETE found in it is not sent.
type RestClientConfig struct {
	Name                 string
	BaseURL              string
	Timeout              uint
	Retries              uint8
	RetrySleepInSeconds  uint
	ProxyURL             string
	PropagateAuthContext bool

	CircuitBreakerResetInSeconds uint
}
