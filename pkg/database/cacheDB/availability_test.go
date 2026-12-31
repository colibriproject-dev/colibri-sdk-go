package cacheDB

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/internal/tcpproxy"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/config"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/test"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testOpenTimeout = 300 * time.Millisecond

// useProxy connects the package to the cache database through a proxy during the test. It returns
// the proxy and the changes of availability.
func useProxy(t *testing.T) (*tcpproxy.Proxy, func() []error) {
	t.Helper()
	test.InitializeCacheDBTest()

	previousInstance, previousGuard := instance, availability
	previousURI, previousTimeout := config.CACHE_URI, config.CACHE_TIMEOUT_MS
	proxy := tcpproxy.New(t, config.CACHE_URI)

	var mu sync.Mutex
	var changes []error
	config.CACHE_URI, config.CACHE_TIMEOUT_MS = proxy.Addr(), 100
	instance = newClient()
	availability = newGuard(testOpenTimeout, func(failure error) {
		mu.Lock()
		defer mu.Unlock()
		changes = append(changes, failure)
	})

	t.Cleanup(func() {
		_ = instance.Close()
		instance, availability = previousInstance, previousGuard
		config.CACHE_URI, config.CACHE_TIMEOUT_MS = previousURI, previousTimeout
	})

	return proxy, func() []error {
		mu.Lock()
		defer mu.Unlock()
		return append([]error(nil), changes...)
	}
}

func TestUnavailable(t *testing.T) {
	for name, fail := range map[string]func(*tcpproxy.Proxy, *testing.T){
		"refuses connections": func(p *tcpproxy.Proxy, _ *testing.T) { p.Refuse() },
		"does not answer":     func(p *tcpproxy.Proxy, t *testing.T) { p.Hang(t) },
	} {
		t.Run("Should stop waiting and recover when it "+name, func(t *testing.T) {
			proxy, changes := useProxy(t)
			cache := NewCache[userCached]("unavailable", time.Minute)
			ctx, user := t.Context(), userCached{Id: 1}
			require.NoError(t, cache.Set(ctx, user))

			fail(proxy, t)
			for range failuresToOpen {
				start := time.Now()
				_, err := cache.One(ctx)
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrUnavailable)
				// two attempts that wait for the timeout, with some slack for a slow machine
				assert.Less(t, time.Since(start), time.Second)
			}

			accepted, start := proxy.Accepted(), time.Now()
			_, err := cache.One(ctx)
			assert.ErrorIs(t, err, ErrUnavailable)
			_, err = cache.Many(ctx)
			assert.ErrorIs(t, err, ErrUnavailable)
			assert.ErrorIs(t, cache.Set(ctx, user), ErrUnavailable)
			assert.Less(t, time.Since(start), 50*time.Millisecond)
			assert.Equal(t, accepted, proxy.Accepted())

			err = cache.Del(ctx)
			require.Error(t, err)
			assert.NotErrorIs(t, err, ErrUnavailable)

			// a new attempt that fails is not another change
			time.Sleep(testOpenTimeout + 50*time.Millisecond)
			_, err = cache.One(ctx)
			require.Error(t, err)
			assert.NotErrorIs(t, err, ErrUnavailable)
			_, err = cache.One(ctx)
			require.ErrorIs(t, err, ErrUnavailable)
			require.Len(t, changes(), 1)
			assert.Error(t, changes()[0])

			proxy.Restore(t)
			require.NoError(t, cache.Del(ctx), "Del must work before the others are back")
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				assert.NoError(c, cache.Set(ctx, user))
			}, 5*time.Second, 20*time.Millisecond)
			result, err := cache.One(ctx)
			require.NoError(t, err)
			assert.Equal(t, &user, result)
			require.Len(t, changes(), 2)
			assert.NoError(t, changes()[1])
			require.NoError(t, cache.Del(ctx))
		})
	}
}

func TestErrorsThatAreNotFailures(t *testing.T) {
	proxy, changes := useProxy(t)
	cache := NewCache[userCached]("not-failures", time.Minute)
	ctx := t.Context()

	for range failuresToOpen + 1 {
		result, err := cache.One(ctx)
		require.NoError(t, err)
		assert.Nil(t, result)

		_, err = cache.PerTenant().One(ctx)
		assert.ErrorIs(t, err, ErrScopeWithoutIdentity)
		_, err = cache.PerRequest().One(ctx)
		assert.ErrorIs(t, err, ErrRequestRequired)

		canceled, cancel := context.WithCancel(ctx)
		cancel()
		_, err = cache.One(canceled)
		assert.Error(t, err)
	}

	require.NoError(t, instance.LPush(ctx, cache.getNamePrefixed(), "not a string").Err())
	for range failuresToOpen + 1 {
		_, err := cache.One(ctx)
		assert.ErrorContains(t, err, "WRONGTYPE")
	}
	require.NoError(t, cache.Set(ctx, "not a user"))
	for range failuresToOpen + 1 {
		_, err := cache.One(ctx)
		assert.ErrorContains(t, err, "json")
	}
	require.NoError(t, cache.Del(ctx))

	proxy.Hang(t)
	for range failuresToOpen + 1 {
		expired, cancel := context.WithTimeout(ctx, -time.Second)
		_, err := cache.One(expired)
		cancel()
		assert.ErrorIs(t, err, context.DeadlineExceeded)

		canceled, cancel := context.WithCancel(ctx)
		time.AfterFunc(20*time.Millisecond, cancel)
		_, err = cache.One(canceled)
		assert.Error(t, err)
		assert.NotErrorIs(t, err, ErrUnavailable)
	}

	assert.Empty(t, changes())
}

func TestDeadlineOfTheContextIsAFailure(t *testing.T) {
	proxy, changes := useProxy(t)
	cache := NewCache[userCached]("deadline", time.Minute)
	one := func() (time.Duration, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := cache.One(ctx)
		return time.Since(start), err
	}

	proxy.Hang(t)
	for range failuresToOpen {
		elapsed, err := one()
		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrUnavailable)
		assert.Less(t, elapsed, 90*time.Millisecond, "the deadline of the context must limit it")
	}

	_, err := one()
	assert.ErrorIs(t, err, ErrUnavailable)
	assert.Len(t, changes(), 1)
}

func TestOnlyConsecutiveFailuresOpen(t *testing.T) {
	changes := 0
	g := newGuard(time.Minute, func(error) { changes++ })
	fail := func() error { return errors.New("connection refused") }

	for range failuresToOpen - 1 {
		_ = g.run(t.Context(), fail)
	}
	require.NoError(t, g.run(t.Context(), func() error { return nil }))
	for range failuresToOpen - 1 {
		_ = g.run(t.Context(), fail)
	}
	assert.Zero(t, changes)

	// slow failures count too
	time.Sleep(1100 * time.Millisecond)
	_ = g.run(t.Context(), fail)
	assert.Equal(t, 1, changes)
}

func TestWaitForConnection(t *testing.T) {
	proxy, _ := useProxy(t)

	t.Run("Should wait for a cache database that is starting", func(t *testing.T) {
		proxy.Refuse()
		restored := make(chan struct{})
		go func() {
			defer close(restored)
			time.Sleep(300 * time.Millisecond)
			proxy.Restore(t)
		}()

		assert.NoError(t, waitForConnection(instance, startupTimeout))
		<-restored
	})

	t.Run("Should return the error after the limit", func(t *testing.T) {
		proxy.Refuse()
		assert.Error(t, waitForConnection(instance, 200*time.Millisecond))
		proxy.Restore(t)
	})

	t.Run("Should not wait when the connection is refused by an answer", func(t *testing.T) {
		client := redis.NewClient(&redis.Options{Addr: config.CACHE_URI, DB: 9999})
		defer client.Close()

		start := time.Now()
		assert.Error(t, waitForConnection(client, startupTimeout))
		assert.Less(t, time.Since(start), startupTimeout/2)
	})
}
