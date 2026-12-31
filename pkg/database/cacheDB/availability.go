package cacheDB

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/logging"
	"github.com/mercari/go-circuitbreaker"
	"github.com/redis/go-redis/v9"
)

const (
	// failuresToOpen is how many consecutive failures make the operations stop trying.
	failuresToOpen = 3
	// openTimeout is how long the operations fail immediately before trying again.
	openTimeout = 10 * time.Second
	// startupTimeout is how long Initialize waits for a cache database that is still starting.
	startupTimeout = 5 * time.Second
	// startupInterval is the time between the attempts of Initialize.
	startupInterval = 100 * time.Millisecond

	errRedisLoading string = "LOADING"
)

// ErrUnavailable is returned by One, Many and Set, without trying to reach the cache database,
// for some seconds after consecutive connection failures or timeouts.
var ErrUnavailable = errors.New("cache database unavailable")

// guard stops the operations from waiting for a cache database that is not answering.
type guard struct {
	breaker     *circuitbreaker.CircuitBreaker
	lastFailure atomic.Pointer[error]
}

// newGuard creates a guard for one connection.
//
// openTimeout: how long the operations fail immediately after consecutive failures.
// onChange: called when the cache database becomes unavailable, with the last failure, and with
// nil when it is available again. Failed attempts in between do not call it.
func newGuard(openTimeout time.Duration, onChange func(failure error)) *guard {
	g := &guard{}
	g.breaker = circuitbreaker.New(
		circuitbreaker.WithOpenTimeout(openTimeout),
		circuitbreaker.WithTripFunc(circuitbreaker.NewTripFuncConsecutiveFailures(failuresToOpen)),
		circuitbreaker.WithHalfOpenMaxSuccesses(1),
		// by default the count restarts every second, so failures that take long would never open it
		circuitbreaker.WithCounterResetInterval(-1),
		circuitbreaker.WithOnStateChangeHookFn(func(from, to circuitbreaker.State) {
			switch {
			case from == circuitbreaker.StateClosed && to == circuitbreaker.StateOpen:
				onChange(*g.lastFailure.Load())
			case to == circuitbreaker.StateClosed:
				onChange(nil)
			}
		}),
	)

	return g
}

// run executes an operation of the cache database, unless it is unavailable.
//
// Reaching the deadline of ctx during the operation is a failure, otherwise callers with short
// deadlines would always wait until the end of them. It is not a failure if the caller canceled
// ctx, or if ctx had already ended before: that says nothing about the cache database.
//
// Returns ErrUnavailable or the error of the operation.
func (g *guard) run(ctx context.Context, operation func() error) error {
	if !g.breaker.Ready() {
		return ErrUnavailable
	}

	alreadyEnded := ctx.Err() != nil
	err := operation()
	switch {
	case err == nil || isAnswer(err):
		g.breaker.Success()
	case !alreadyEnded && !errors.Is(ctx.Err(), context.Canceled):
		g.lastFailure.Store(&err)
		g.breaker.Fail()
	}

	return err
}

// isAnswer tells whether the error is an answer of the cache database, such as a missing entry.
func isAnswer(err error) bool {
	_, ok := errors.AsType[redis.Error](err)
	return ok
}

// logAvailability records when the cache database becomes unavailable and available again.
func logAvailability(failure error) {
	if failure != nil {
		logging.Error(context.Background()).Err(failure).Msg("Cache database unavailable, it will not be used for some seconds")
		return
	}

	logging.Info(context.Background()).Msg("Cache database available again")
}

// waitForConnection waits until the cache database answers, for at most the given time.
//
// Returns the last error. A refusal, such as a wrong password, is returned immediately.
func waitForConnection(client *redis.Client, limit time.Duration) error {
	for deadline := time.Now().Add(limit); ; time.Sleep(startupInterval) {
		err := client.Ping(context.Background()).Err()
		refused := err != nil && isAnswer(err) && !strings.HasPrefix(err.Error(), errRedisLoading)
		if err == nil || refused || time.Now().After(deadline) {
			return err
		}
	}
}
