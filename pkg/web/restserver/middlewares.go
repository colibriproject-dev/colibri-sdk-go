package restserver

import (
	"fmt"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/config"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/logging"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring"
	colibrimonitoringbase "github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring/colibri-monitoring-base"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/security"
	otelfiber "github.com/gofiber/contrib/v3/otel"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/gofiber/utils/v2"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const (
	authorizationHeader = "Authorization"
	userIDHeader        = "X-User-Id"
	tenantIDHeader      = "X-Tenant-Id"

	attrHTTPRoute         = "http.route"
	attrHTTPRequestMethod = "http.request.method"
)

type MiddlewareError struct {
	Err        error `json:"error"`
	StatusCode int   `json:"statusCode"`
}

func (e MiddlewareError) Error() string {
	return e.Err.Error()
}

func NewMiddlewareError(statusCode int, err error) *MiddlewareError {
	return &MiddlewareError{StatusCode: statusCode, Err: err}
}

type CustomMiddleware interface {
	Apply(ctx WebContext) *MiddlewareError
}

type CustomAuthenticationMiddleware interface {
	Apply(ctx WebContext) (*security.AuthenticationContext, error)
}

// requiresAuthentication reports whether the request targets an authenticated route. The
// comparison ignores case because the router does too, and it covers both the path the router
// matches and its decoded form, so neither spelling skips the authentication. The query
// string is left out: it does not select the route.
func requiresAuthentication(c fiber.Ctx) bool {
	prefix := string(AuthenticatedApi)

	return strings.Contains(strings.ToLower(c.Path()), prefix) ||
		strings.Contains(strings.ToLower(string(c.Request().URI().Path())), prefix)
}

func unauthorized(c fiber.Ctx, err error) error {
	return c.Status(http.StatusUnauthorized).JSON(Error{Error: err.Error()})
}

func authenticationContextFiberMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		if !requiresAuthentication(c) {
			return c.Next()
		}

		tenantID := string(c.Request().Header.Peek(tenantIDHeader))
		userID := string(c.Request().Header.Peek(userIDHeader))
		authCtx := security.NewAuthenticationContext(tenantID, userID)
		if authCtx.Valid() {
			newCtx := authCtx.SetInContext(c.Context())
			c.SetContext(newCtx)
			return c.Next()
		}

		return unauthorized(c, errUserUnauthenticated)
	}
}

func customAuthenticationContextFiberMiddleware() fiber.Handler {
	return func(ctx fiber.Ctx) error {
		webCtx := &fiberWebContext{ctx: ctx}
		authCtx, err := customAuth.Apply(webCtx)
		if err != nil {
			return unauthorized(ctx, err)
		}

		if authCtx == nil {
			if requiresAuthentication(ctx) {
				return unauthorized(ctx, errUserUnauthenticated)
			}
			return ctx.Next()
		}

		newCtx := authCtx.SetInContext(ctx.Context())
		ctx.SetContext(newCtx)
		return ctx.Next()
	}
}

func newOpenTelemetryFiberMiddleware() fiber.Handler {
	return otelfiber.Middleware(
		otelfiber.WithoutMetrics(true),
		otelfiber.WithSpanNameFormatter(func(ctx fiber.Ctx) string {
			// utils.CopyString: GetRespHeader returns an UnsafeString backed by fasthttp's
			// buffer, which is reused for the next request on the same keep-alive connection.
			// Without copying, the span/metric attribute value mutates after the request ends
			// — e.g. "/public/v1/subscription-plans" becomes "/health/v1/subscription-plans"
			// when "/health" overwrites the first bytes of the buffer.
			route := utils.CopyString(ctx.GetRespHeader(parameterizedURLHeaderKey))
			if route == "" {
				route = ctx.Route().Path
			}
			trace.SpanFromContext(ctx.Context()).SetAttributes(attribute.String(attrHTTPRoute, route))
			return fmt.Sprintf("%s %s", ctx.Method(), route)
		}),
	)
}

func httpMetricsFiberMiddleware() fiber.Handler {
	meter := otel.GetMeterProvider().Meter("github.com/colibriproject-dev/colibri-sdk-go")

	// HTTP semconv stable v1 (semconv >= 1.23): `http.server.request.duration` in seconds.
	// New Relic APM derives the Transactions view from this metric name + `http.route`
	// attribute; the older `http.server.duration` (milliseconds) is shown as "unknown".
	httpDuration, _ := meter.Float64Histogram(monitoring.MetricHTTPServerRequestDuration,
		metric.WithUnit("s"),
		metric.WithDescription("Duration of HTTP server requests"),
		metric.WithExplicitBucketBoundaries(colibrimonitoringbase.DurationBucketsSeconds...),
	)
	activeRequests, _ := meter.Int64UpDownCounter(monitoring.MetricHTTPServerActiveRequests,
		metric.WithUnit("{request}"),
		metric.WithDescription("Number of active HTTP server requests"),
	)
	requestSize, _ := meter.Int64Histogram(monitoring.MetricHTTPServerRequestBodySize,
		metric.WithUnit("By"),
		metric.WithDescription("Size of HTTP server request bodies"),
	)
	responseSize, _ := meter.Int64Histogram(monitoring.MetricHTTPServerResponseBodySize,
		metric.WithUnit("By"),
		metric.WithDescription("Size of HTTP server response bodies"),
	)

	return func(c fiber.Ctx) error {
		start := time.Now()
		ctx := c.Context()

		reqAttrs := []attribute.KeyValue{
			attribute.String("url.scheme", utils.CopyString(c.Protocol())),
			attribute.String("server.address", utils.CopyString(c.Hostname())),
			attribute.String(attrHTTPRequestMethod, utils.CopyString(c.Method())),
		}
		reqBodySize := int64(len(c.Request().Body()))

		activeRequests.Add(ctx, 1, metric.WithAttributes(reqAttrs...))
		defer func() {
			// utils.CopyString — see comment in newOpenTelemetryFiberMiddleware: without
			// copying, the metric attribute value mutates when fasthttp reuses the response
			// header buffer for the next request on the same connection.
			route := utils.CopyString(c.GetRespHeader(parameterizedURLHeaderKey))
			if route == "" {
				route = c.Route().Path
			}

			respAttrs := append(reqAttrs,
				attribute.Int("http.response.status_code", c.Response().StatusCode()),
				attribute.String(attrHTTPRoute, route),
			)

			activeRequests.Add(ctx, -1, metric.WithAttributes(reqAttrs...))
			httpDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(respAttrs...))
			requestSize.Record(ctx, reqBodySize, metric.WithAttributes(respAttrs...))
			responseSize.Record(ctx, int64(len(c.Response().Body())), metric.WithAttributes(respAttrs...))
		}()

		return c.Next()
	}
}

func accessControlFiberMiddleware() fiber.Handler {
	return cors.New(cors.Config{
		AllowOrigins:     splitCORSValues(config.CORS_ALLOW_ORIGINS),
		AllowMethods:     splitCORSValues(config.CORS_ALLOW_METHODS),
		AllowHeaders:     splitCORSValues(config.CORS_ALLOW_HEADERS),
		ExposeHeaders:    splitCORSValues(config.CORS_EXPOSE_HEADERS),
		AllowCredentials: config.CORS_ALLOW_CREDENTIALS,
		MaxAge:           config.CORS_MAX_AGE,
	})
}

// splitCORSValues converts a comma-separated CORS config string into the []string
// slice required by Fiber v3's cors.Config. Empty values yield a nil slice so the
// middleware falls back to its own defaults instead of a single empty entry.
func splitCORSValues(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}

	parts := strings.Split(value, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			values = append(values, trimmed)
		}
	}

	return values
}

func panicRecoverMiddleware() fiber.Handler {
	panics := monitoring.Counter(monitoring.MetricHTTPServerPanicRecovered,
		"Number of panics recovered while serving HTTP requests", "{panic}")

	return func(c fiber.Ctx) (err error) {
		defer func() {
			if r := recover(); r != nil {
				logging.Error(c.Context()).
					Err(fmt.Errorf("%v", r)).
					AddParam("path", c.Path()).
					AddParam("method", c.Method()).
					Msg("panic recovered")

				panics.AddAttrs(c.Context(), 1, panicAttrs(c))

				c.Status(fiber.StatusInternalServerError)
				err = c.JSON(Error{Error: "internal server error occurred"})
			}
		}()

		return c.Next()
	}
}

// panicAttrs identifies the route that panicked by its template, never its path, which is
// unbounded. The template is set by the route handler, so a panic raised before it — in a
// middleware — falls back to the matched route. The set is built on every panic: they are
// rare enough that caching it would buy nothing.
func panicAttrs(c fiber.Ctx) colibrimonitoringbase.Attrs {
	// copied because both values may be backed by fasthttp buffers reused by the next request
	route := utils.CopyString(c.GetRespHeader(parameterizedURLHeaderKey))
	if route == "" {
		route = utils.CopyString(c.Route().Path)
	}

	return colibrimonitoringbase.NewAttrs(
		attrHTTPRequestMethod, utils.CopyString(c.Method()),
		attrHTTPRoute, route,
	)
}

func correlationIdMiddleware() fiber.Handler {
	return func(ctx fiber.Ctx) error {
		correlationID := ctx.Get("X-Correlation-ID")
		if correlationID == "" {
			correlationID = uuid.New().String()
		} else {
			correlationID = utils.CopyString(correlationID)
		}
		ctx.SetContext(logging.InjectCorrelationIDInContext(ctx.Context(), correlationID))
		if monitoring.UseTracing() {
			txn := monitoring.GetTransactionInContext(ctx.Context())
			monitoring.AddTransactionAttribute(txn, logging.CorrelationIDParam, correlationID)
		}
		return ctx.Next()
	}
}
