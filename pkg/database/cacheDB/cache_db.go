package cacheDB

import (
	"context"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/config"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/logging"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/observer"
	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
)

type cacheDBObserver struct{}

var instance *redis.Client

// availability guards the operations of the instance.
var availability *guard

// stopMetrics ends the pool metric callbacks when the connection is closed. It is nil when
// metrics are disabled.
var stopMetrics chan struct{}

// Initialize starts the connection with the cache database.
func Initialize() {
	if instance != nil {
		logging.Info(context.Background()).Msg("Cache database already connected")
		return
	}

	redisClient := newClient()

	if monitoring.UseTracing() {
		if err := redisotel.InstrumentTracing(redisClient); err != nil {
			logging.Fatal(context.Background()).Err(err).Msg("An error occurred while trying to instrument tracing")
		}
	}

	stopMetrics = instrumentMetrics(redisClient)

	if err := waitForConnection(redisClient, startupTimeout); err != nil {
		logging.
			Fatal(context.Background()).
			Err(err).
			Msg("An error occurred while trying to connect to the cache database")
	}

	availability = newGuard(openTimeout, logAvailability)
	instance = redisClient
	observer.Attach(cacheDBObserver{})
	logging.Info(context.Background()).Msg("Cache database connected")
}

// newClient creates the client with limits for an unavailable cache database, because the ones of
// go-redis add up to many seconds in each operation.
func newClient() *redis.Client {
	timeout := time.Duration(config.CACHE_TIMEOUT_MS) * time.Millisecond

	return redis.NewClient(&redis.Options{
		Addr:                  config.CACHE_URI,
		Password:              config.CACHE_PASSWORD,
		DialTimeout:           timeout,
		ReadTimeout:           timeout,
		WriteTimeout:          timeout,
		PoolTimeout:           timeout,
		DialerRetries:         1,
		MaxRetries:            1, // for a connection of the pool that the server has closed
		ContextTimeoutEnabled: true,
	})
}

// instrumentMetrics reports the connection pool metrics (db.client.connections.*) when the
// metric signal is enabled, returning the channel that stops them. A failure costs the
// metrics only, so it is logged instead of aborting the boot.
func instrumentMetrics(client *redis.Client) chan struct{} {
	if !monitoring.UseMetrics() {
		return nil
	}

	stop := make(chan struct{})
	// the SDK has no dashboards on the legacy UpDownCounter types, so the cumulative pool
	// stats are exported as the counters the database semantic conventions specify
	err := redisotel.InstrumentMetrics(client,
		redisotel.WithSemConvCompliantMetrics(true),
		redisotel.WithCloseChan(stop),
	)
	if err != nil {
		logging.Warn(context.Background()).Err(err).Msg("An error occurred while trying to instrument metrics")
		return nil
	}

	return stop
}

// Close closes the cache connection safely. It runs in the closing phase of the graceful
// shutdown, so the work that reads and writes the cache has already been drained.
//
// No parameters.
// No return values.
func (o cacheDBObserver) Close() {
	logging.Info(context.Background()).Msg("closing cache connection")
	if stopMetrics != nil {
		close(stopMetrics)
		stopMetrics = nil
	}
	if err := instance.Close(); err != nil {
		logging.
			Error(context.Background()).
			Err(err).
			Msg("error when closing cache connection")
	}
}
