package cacheDB

import (
	"context"
	"testing"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/config"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCacheKeyPerRequest(t *testing.T) {
	// SHA-256 of "3:GET2:/a"
	const hash = "::request:65c73aa956f21183cbcd4fd8961f291e76240f18e784a0f15605b98a59dc9640"
	cache := NewCache[userCached]("key", time.Hour)
	prefix := config.APP_NAME + "::key"
	ctx := contextOf("t", "u")

	for name, tc := range map[string]struct {
		cache *Cache[userCached]
		ctx   context.Context
		key   string
		err   error
	}{
		"include the request":                 {cache.PerRequest().WithRequest("GET", "/a"), ctx, prefix + hash, nil},
		"include the request without opt-in":  {cache.WithRequest("GET", "/a"), ctx, prefix + hash, nil},
		"include the tenant and request":      {cache.PerTenant().PerRequest().WithRequest("GET", "/a"), ctx, prefix + "::tenant:t" + hash, nil},
		"include the user and request":        {cache.PerUser().PerRequest().WithRequest("GET", "/a"), ctx, prefix + "::tenant:t::user:u" + hash, nil},
		"accept the scope after the request":  {cache.WithRequest("GET", "/a").PerTenant(), ctx, prefix + "::tenant:t" + hash, nil},
		"fail without the request":            {cache.PerRequest(), ctx, "", ErrRequestRequired},
		"fail with a request without parts":   {cache.WithRequest(), ctx, "", ErrRequestRequired},
		"fail without the tenant":             {cache.PerTenant().WithRequest("GET", "/a"), t.Context(), "", ErrScopeWithoutIdentity},
		"fail per tenant without the request": {cache.PerRequest().PerTenant(), ctx, "", ErrRequestRequired},
	} {
		t.Run("Should "+name, func(t *testing.T) {
			key, err := tc.cache.getKey(tc.ctx)
			assert.Equal(t, tc.key, key)
			assert.ErrorIs(t, err, tc.err)
		})
	}

	t.Run("Should not have the same key for different parts", func(t *testing.T) {
		keys := map[string][]string{}
		for _, parts := range [][]string{{"ab", "c"}, {"a", "bc"}, {"abc"}, {"abc", ""}, {"", "abc"}, {"c", "ab"}, {"a1:b"}, {"a", "b"}, {""}} {
			key, err := cache.WithRequest(parts...).getKey(ctx)
			require.NoError(t, err)
			assert.NotContains(t, keys, key, "%q and %q", parts, keys[key])
			keys[key] = parts
		}
	})

	t.Run("Should not change the original cache", func(t *testing.T) {
		original := NewCache[userCached]("original", time.Minute)
		perRequest := original.PerRequest()
		identified := perRequest.WithRequest("a")

		assert.Equal(t, NewCache[userCached]("original", time.Minute), original)
		assert.False(t, original.IsPerRequest())
		assert.True(t, perRequest.IsPerRequest())
		assert.Empty(t, perRequest.request)
		assert.Equal(t, time.Minute, identified.ttl)
	})
}

func TestCachePerRequest(t *testing.T) {
	test.InitializeCacheDBTest()
	Initialize()
	ctx := t.Context()
	cache := NewCache[userCached]("per-request", time.Minute).PerRequest()

	t.Run("Should separate requests", func(t *testing.T) {
		one, two := userCached{Id: 1, Name: "User 1"}, userCached{Id: 2, Name: "User 2"}
		first, second := cache.WithRequest("1"), cache.WithRequest("2")

		require.NoError(t, first.Set(ctx, one))
		require.NoError(t, second.Set(ctx, two))
		require.NoError(t, first.Del(ctx))

		result, err := first.One(ctx)
		require.NoError(t, err)
		assert.Nil(t, result)
		result, err = second.One(ctx)
		require.NoError(t, err)
		assert.Equal(t, &two, result)
		require.NoError(t, second.Del(ctx))
	})

	t.Run("Should return an error in every operation without the request", func(t *testing.T) {
		_, err := cache.One(ctx)
		assert.ErrorIs(t, err, ErrRequestRequired)
		_, err = cache.Many(ctx)
		assert.ErrorIs(t, err, ErrRequestRequired)
		assert.ErrorIs(t, cache.Set(ctx, userCached{}), ErrRequestRequired)
		assert.ErrorIs(t, cache.Del(ctx), ErrRequestRequired)
	})
}
