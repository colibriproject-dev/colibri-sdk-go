[![Reliability Rating](https://sonarcloud.io/api/project_badges/measure?project=colibri-project-dev_colibri-sdk-go&metric=reliability_rating)](https://sonarcloud.io/summary/new_code?id=colibri-project-dev_colibri-sdk-go)
[![Quality Gate Status](https://sonarcloud.io/api/project_badges/measure?project=colibri-project-dev_colibri-sdk-go&metric=alert_status)](https://sonarcloud.io/summary/new_code?id=colibri-project-dev_colibri-sdk-go)
[![Lines of Code](https://sonarcloud.io/api/project_badges/measure?project=colibri-project-dev_colibri-sdk-go&metric=ncloc)](https://sonarcloud.io/summary/new_code?id=colibri-project-dev_colibri-sdk-go)
[![Coverage](https://sonarcloud.io/api/project_badges/measure?project=colibri-project-dev_colibri-sdk-go&metric=coverage)](https://sonarcloud.io/summary/new_code?id=colibri-project-dev_colibri-sdk-go)
[![Maintainability Rating](https://sonarcloud.io/api/project_badges/measure?project=colibri-project-dev_colibri-sdk-go&metric=sqale_rating)](https://sonarcloud.io/summary/new_code?id=colibri-project-dev_colibri-sdk-go)

Available languages: [English](README.md) | [Português](README.pt-BR.md)

# colibri-sdk-go

A comprehensive library for building Go applications with support for multiple services and features.

## Table of Contents

* [Introduction](#introduction)
* [Project Status](#project-status)
* [Features](#features)
* [Installation](#installation)
* [Usage](#usage)
* [Authentication context](#authentication-context)
* [Contributing](#contributing)
* [License](#license)

## Introduction

`colibri-sdk-go` is a set of tools and libraries designed to make it easier to develop robust and scalable Go applications. The SDK provides abstractions and implementations for a variety of common services and features, allowing developers to focus on their application’s business logic.

## Project Status

Actively under development.

## Features

`colibri-sdk-go` offers the following features:

### Base
- **cloud**: Cloud service integrations
- **config**: Configuration management for different environments
- **logging**: Flexible and extensible logging system
- **monitoring**: Integration with monitoring and observability tools
- **observer**: Observer pattern implementation for graceful shutdown
- **security**: Security-related functionality
- **test**: Testing utilities
- **transaction**: Transaction management
- **types**: Common types used across the library
- **validator**: Data validation utilities

### Database
- **Cache**: Integration with cache databases (such as Redis)
- **SQL**: Access and management of SQL databases

### Web
- **REST Client**: Client for consuming REST APIs
- **REST Server**: Server for building REST APIs

### Other
- **Messaging**: Messaging services
- **Storage**: Storage services
- **Dependency Injection**: Dependency injection system

## Installation

To install `colibri-sdk-go`, use go get:

```bash
go get github.com/colibriproject-dev/colibri-sdk-go
```

## Usage

To initialize the SDK in your application:

```go
package main

import (
    "github.com/colibriproject-dev/colibri-sdk-go"
)

func main() {
    // Initialize the SDK
    colibri.InitializeApp()

    // Your application here
}
```

## Authentication context

`security.AuthenticationContext` carries the tenant and user of a request. The REST server
fills it in, handlers read it with `ctx.AuthenticationContext()`, and messaging carries it
from the producer to the context the consumer receives, where
`security.GetAuthenticationContext(ctx)` returns it. The REST client forwards it only when
configured to, see [below](#forwarding-it-with-the-rest-client).

Routes with the `AuthenticatedApi` prefix (`/api/`) answer 401 without one:

- **Default**: it is read from the `X-Tenant-Id` and `X-User-Id` headers, both required.
  The SDK **trusts these headers and does not verify them**, so only run the service behind
  a gateway that authenticates the caller and overwrites them.
- **Custom**: `restserver.CustomAuthMiddleware` replaces the default, for example to validate
  a token. It runs on every route: an error answers 401, and a nil context is accepted only
  outside `/api/`.

### Forwarding it with the REST client

Set `PropagateAuthContext` so that the client sends the tenant and user of the request `Ctx` in
the `X-Tenant-Id` and `X-User-Id` headers:

```go
client := restclient.NewRestClient(&restclient.RestClientConfig{
	Name:                 "school-service",
	BaseURL:              "http://school-service",
	PropagateAuthContext: true,
})
```

It is **off by default**. Turn it on only for clients of internal services, so that these ids
never reach third-party APIs.

- Without an authentication context, the request is sent without the headers. Empty values are
  not sent.
- A header set in `Request.Headers` takes precedence, even if empty.
- Both headers, including the ones set in `Request.Headers`, are removed when a redirect leaves
  the original host and port.
- `Request.Cache` **does not separate tenants or users** by default, see [below](#cache-per-tenant-or-user).

### Cache per tenant or user

A cache has a single entry, shared by every tenant and user. If the data depends on them, choose
a scope when creating it:

```go
cacheDB.NewCache[Settings]("settings", time.Hour).PerTenant() // one entry per tenant
cacheDB.NewCache[Profile]("profile", time.Hour).PerUser()     // one per tenant and user
```

This works for direct use, for `sqlDB.NewCachedQuery` and for `Request.Cache` of the REST client.

- The ids come from the authentication context in the `ctx` of each operation. In the REST
  client, the `X-Tenant-Id` and `X-User-Id` set in `Request.Headers` take precedence.
- `Del` removes only the entry of the tenant or user in the `ctx`.
- `PerTenant` requires a tenant, and `PerUser` a user. Without it, cache operations return
  `cacheDB.ErrScopeWithoutIdentity`, while the REST client and the cached queries go to the
  source without using the cache.

### Cache per request

The entry of a cache is also shared by every request that uses it, even with another path. To use
one cache for several requests of the REST client, create it with `PerRequest`, alone or with a
scope:

```go
cache := cacheDB.NewCache[Course]("courses", time.Hour).PerTenant().PerRequest()

request := restclient.Request[Course, any]{
	Ctx: ctx, Client: client, HttpMethod: http.MethodGet, Path: "/courses/1", Cache: cache,
}
response := request.Call()
err := request.DelCache() // removes only the entry of this request
```

- **Key**: the method, `BaseURL`, path, query and body, stored as a SHA-256 hash. The query is
  compared as written: `?a=1&b=2` and `?b=2&a=1` have different entries.
- **Headers** are not part of the key. If the response depends on one, such as `Accept-Language`
  or `Authorization`, use caches with different names.
- **Methods**: any method can be answered by the cache. A `POST` or `DELETE` found in it is
  **not sent**, so set `Cache` only where that is intended, such as a token request.
- **Response**: with or without `PerRequest`, a response from the cache has the status of the
  original one, and `FromCache()` is true. Its `Headers()` are nil, because they are not stored.
  Up to v0.2.10 the status was always 304: replace comparisons with it by `FromCache()`. Entries
  stored by those versions have status 200 until they expire.
- **Multipart** requests are always sent, without using the cache.
- **Invalidation**: `Request.DelCache` removes the entry of an equal request. There is no way to
  remove the entries of all requests at once: they expire with the TTL.
- **Direct use**: `One`, `Many`, `Set` and `Del` return `cacheDB.ErrRequestRequired`, unless the
  entry is chosen with `cache.WithRequest(parts...)`.
- **`sqlDB.NewCachedQuery`** does not support it: the query always goes to the database.

## Cache unavailable

When Redis is unavailable, the REST client and the cached queries of `sqlDB` go to the source, and
the cache is used again by itself when Redis is back.

- **Limit**: `CACHE_TIMEOUT_MS`, 500 by default, applies to each step of an operation: connecting,
  waiting for a free connection, writing and reading. An operation is tried at most twice. If Redis
  usually takes longer than that, such as with very large entries, increase it.
- **Circuit breaker**: after 3 consecutive connection failures or timeouts, `One`, `Many` and `Set`
  return `cacheDB.ErrUnavailable` for 10 seconds, without waiting. It is shared by all caches, and
  the log has one line when it opens and one when the cache is available again.
- **`Del`** and `Request.DelCache` always try, and return an error if they fail. **Handle it**: the
  old entry may still be in Redis, and be served again until its TTL ends.
- **Context**: the deadline of the `ctx` also limits the operations, and reaching it while waiting
  for Redis counts as a failure, but canceling the `ctx` does not. Until the circuit breaker opens,
  a deadline shorter than the limits above may end before the source is called. Deadlines too short
  even for a healthy Redis can also open it.
- **Startup**: `cacheDB.Initialize` waits up to 5 seconds for Redis, and then ends the application.

## REST client retries

`RestClientConfig.Retries` sets how many extra attempts a failed call gets, and
`RetrySleepInSeconds` the wait between them. With `Retries: 2`, a call that keeps failing is
made 3 times.

- **Methods**: only `GET`, `HEAD`, `OPTIONS` and `TRACE` are retried. `POST`, `PUT`, `PATCH`,
  `DELETE` and multipart requests are always sent once.
- **Failures**: transport errors (such as a timeout or a refused connection, even while reading
  the response body) and the status codes 408, 429, 500, 502, 503 and 504. A complete response
  with an invalid body is not retried, and neither are errors that every attempt would repeat:
  an invalid URL or header, a rejected certificate, HTTPS to an HTTP port and too many redirects.
- **Limits**: retries stop when the request context ends or the circuit breaker opens.

Each attempt has its own `Timeout`, so a call can take up to
`(Retries + 1) × Timeout + Retries × RetrySleepInSeconds`.

Retries multiply along a chain of services: with `Retries: 2` in two of them, one call can
become 9 in the last one. Prefer to retry in a single layer, and give the calling service a
timeout longer than the whole cycle above; otherwise the called one keeps retrying after the
caller has given up.

## REST client circuit breaker

Each `RestClient` has a circuit breaker. After 5 consecutive failures it opens for 10 seconds,
and calls fail with `service not available` without reaching the server.

- **Counts as a failure**: a 5xx status code, or no valid response (a transport error or a
  success with an invalid body).
- **Does not count**: any 4xx, including 408 and 429, because the service is answering, and a
  request that is never sent because its URL, method, header or body is invalid.
- **Context**: an attempt interrupted because the `ctx` of the request ended does not count either.
  If the `ctx` always ends before `Timeout`, a service that hangs does not open the circuit breaker.
- **Restarting the count**: a success or a 4xx does it. By default, the time does not matter: the
  failures can be slow or far apart.
- **`CircuitBreakerResetInSeconds`**: optional, in `RestClientConfig`. Also restarts the count at each
  interval, so that old failures are forgotten. It is a fixed cycle, which can restart in the middle
  of a sequence of failures. Use a value well above the time of 5 consecutive failures: with
  `Timeout: 10`, they take 50 seconds, plus the waits between retries, and with a shorter interval
  a service that hangs may never open the circuit breaker.

The count is shared by every call of the client, whatever the path, and each retry adds to it.
Use one client per service, so that a failing one does not block the others.

## Observability

The SDK exports OpenTelemetry traces and metrics. Traces and metrics are independent
signals: **metrics are enabled by default** and scrapable on `/metrics` with no
configuration, while traces need an OTLP collector.

| Variable                              | Required | Description                                                                                                                           |
|---------------------------------------|----------|---------------------------------------------------------------------------------------------------------------------------------------|
| `OTEL_EXPORTER_OTLP_ENDPOINT`         | No       | OTLP collector endpoint — accepts `host:port` or full URL (e.g. `http://localhost:4318`). Enables traces and the OTLP metric exporter |
| `OTEL_EXPORTER_OTLP_HEADERS`          | No       | Comma-separated `key=value` headers (e.g. `api-key=secret,x-env=prod`)                                                                |
| `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` | No       | Override endpoint for the metrics signal only. Defaults to `OTEL_EXPORTER_OTLP_ENDPOINT`                                              |
| `OTEL_SERVICE_NAME`                   | No       | Service name reported to the backend. Defaults to `APP_NAME`                                                                          |
| `OTEL_TRACES_ENABLED`                 | No       | Kill switch for traces. Default `true` — traces still require a collector endpoint                                                    |
| `OTEL_METRICS_ENABLED`                | No       | Kill switch for metrics, covering both readers. Default `true`                                                                        |
| `OTEL_METRICS_PROMETHEUS_ENABLED`     | No       | Exposes metrics on `/metrics` through the Prometheus registry. Default `true`                                                         |

### Signal combinations

| Configuration                                         | Traces | `/metrics` | OTLP metrics |
|-------------------------------------------------------|--------|------------|--------------|
| Nothing set (default)                                 | off    | **on**     | off          |
| `OTEL_EXPORTER_OTLP_ENDPOINT` set                     | on     | on         | on           |
| Endpoint set, `OTEL_METRICS_PROMETHEUS_ENABLED=false` | on     | off        | on           |
| Endpoint set, `OTEL_TRACES_ENABLED=false`             | off    | on         | on           |
| `OTEL_METRICS_ENABLED=false` and no endpoint          | off    | off        | off          |

With at least one signal enabled the SDK automatically:
- Emits HTTP server metrics (`http.server.request.duration`, …) from its own middleware, and HTTP client metrics (`http.client.request.duration`) via `otelhttp`
- Emits SQL call and connection pool metrics (`db.sql.*`) via `otelsql`, and Redis pool metrics (`db.client.connections.*`) via `redisotel`
- Emits messaging, storage and recovered-panic metrics from the SDK modules
- Emits Go runtime metrics (memory, GC, goroutines) via `opentelemetry-contrib/instrumentation/runtime`
- Enriches every resource with `service.name`, `service.version`, and `service.instance.id`

A disabled signal gets a noop provider, so instrumented code keeps working and simply
reports nothing.

> **Note:** `OTEL_EXPORTER_OTLP_ENDPOINT` should be the base endpoint without signal-specific paths. The SDK appends `/v1/traces` and `/v1/metrics` automatically.

### Metrics

The metrics the SDK emits, the naming, unit and cardinality conventions, and how to record
business metrics — building `Attrs` once, observable gauges, testing with
`monitoringtest` — are documented in
[docs/observability/metrics.md](docs/observability/metrics.md).

### Dashboards and alerts

Grafana dashboards (HTTP, messaging, data stores, Go runtime) and Prometheus alert rules for
the metrics above ship in [observability/](observability/README.md), versioned with the code
that emits the metrics. CI fails when one of them queries a metric the SDK does not emit.

## Contributing

Contributions are welcome! Please read the [Code of Conduct](CODE_OF_CONDUCT.md) before contributing.

To contribute:
1. Fork the repository
2. Create a feature branch (`git checkout -b feature/amazing-feature`)
3. Commit your changes (`git commit -m 'Add some amazing feature'`)
4. Push to the branch (`git push origin feature/amazing-feature`)
5. Open a Pull Request

## License

This project is licensed under the Apache 2.0 License - see the [LICENSE](LICENSE) file for details.

