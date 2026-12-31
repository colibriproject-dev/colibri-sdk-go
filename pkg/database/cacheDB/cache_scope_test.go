package cacheDB

import (
	"context"
	"testing"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/config"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/security"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func contextOf(tenantID, userID string) context.Context {
	return security.NewAuthenticationContext(tenantID, userID).SetInContext(context.Background())
}

func TestCacheKey(t *testing.T) {
	cache := NewCache[userCached]("key", time.Hour)
	prefix := config.APP_NAME + "::key"

	for name, tc := range map[string]struct {
		cache *Cache[userCached]
		ctx   context.Context
		key   string
		err   error
	}{
		"keep the key without scope":                 {cache, contextOf("t", "u"), prefix, nil},
		"keep the key without scope nor context":     {cache, context.Background(), prefix, nil},
		"include the tenant":                         {cache.PerTenant(), contextOf("t", "u"), prefix + "::tenant:t", nil},
		"include the tenant without a user":          {cache.PerTenant(), contextOf("t", ""), prefix + "::tenant:t", nil},
		"include the tenant and user":                {cache.PerUser(), contextOf("t", "u"), prefix + "::tenant:t::user:u", nil},
		"include the user without a tenant":          {cache.PerUser(), contextOf("", "u"), prefix + "::tenant:::user:u", nil},
		"escape the ids":                             {cache.PerUser(), contextOf("t::user:%", "u"), prefix + "::tenant:t%3A%3Auser%3A%25::user:u", nil},
		"fail per tenant without a context":          {cache.PerTenant(), context.Background(), "", ErrScopeWithoutIdentity},
		"fail per tenant without a tenant":           {cache.PerTenant(), contextOf("", "u"), "", ErrScopeWithoutIdentity},
		"fail per user without a context":            {cache.PerUser(), context.Background(), "", ErrScopeWithoutIdentity},
		"fail per user without a user":               {cache.PerUser(), contextOf("t", ""), "", ErrScopeWithoutIdentity},
		"use the last scope when it is chosen twice": {cache.PerUser().PerTenant(), contextOf("t", "u"), prefix + "::tenant:t", nil},
	} {
		t.Run("Should "+name, func(t *testing.T) {
			key, err := tc.cache.getKey(tc.ctx)
			assert.Equal(t, tc.key, key)
			assert.ErrorIs(t, err, tc.err)
		})
	}

	t.Run("Should not have the same key for ids that contain the separator", func(t *testing.T) {
		first, err := cache.PerUser().getKey(contextOf("a::user:b", "c"))
		require.NoError(t, err)
		second, err := cache.PerUser().getKey(contextOf("a", "b::user:c"))
		require.NoError(t, err)
		assert.NotEqual(t, first, second)
	})

	t.Run("Should not change the original cache", func(t *testing.T) {
		original := NewCache[userCached]("original", time.Minute)
		scoped := original.PerTenant()

		assert.Equal(t, NewCache[userCached]("original", time.Minute), original)
		assert.Equal(t, time.Minute, scoped.ttl)
	})
}

func TestScopedCache(t *testing.T) {
	test.InitializeCacheDBTest()
	Initialize()

	one, two := userCached{Id: 1, Name: "User 1"}, userCached{Id: 2, Name: "User 2"}

	for name, tc := range map[string]struct {
		cache         *Cache[userCached]
		first, second context.Context
	}{
		"tenants":                {NewCache[userCached]("scope-tenants", time.Minute).PerTenant(), contextOf("a", "u"), contextOf("b", "u")},
		"users of one tenant":    {NewCache[userCached]("scope-users", time.Minute).PerUser(), contextOf("a", "u"), contextOf("a", "v")},
		"tenants with same user": {NewCache[userCached]("scope-both", time.Minute).PerUser(), contextOf("a", "u"), contextOf("b", "u")},
	} {
		t.Run("Should separate "+name, func(t *testing.T) {
			require.NoError(t, tc.cache.Set(tc.first, one))
			result, err := tc.cache.One(tc.second)
			require.NoError(t, err)
			assert.Nil(t, result)

			require.NoError(t, tc.cache.Set(tc.second, two))
			result, err = tc.cache.One(tc.first)
			require.NoError(t, err)
			assert.Equal(t, &one, result)

			require.NoError(t, tc.cache.Del(tc.first))
			result, err = tc.cache.One(tc.first)
			require.NoError(t, err)
			assert.Nil(t, result)
			result, err = tc.cache.One(tc.second)
			require.NoError(t, err)
			assert.Equal(t, &two, result)
			require.NoError(t, tc.cache.Del(tc.second))
		})
	}

	t.Run("Should share the entry between users of one tenant", func(t *testing.T) {
		cache := NewCache[[]userCached]("scope-shared", time.Minute).PerTenant()

		require.NoError(t, cache.Set(contextOf("a", "u"), []userCached{one}))
		result, err := cache.One(contextOf("a", "v"))
		require.NoError(t, err)
		assert.Equal(t, &[]userCached{one}, result)
		require.NoError(t, cache.Del(contextOf("a", "v")))
	})

	t.Run("Should return an error in every operation without identity", func(t *testing.T) {
		cache := NewCache[userCached]("scope-without-identity", time.Minute).PerTenant()
		ctx := t.Context()

		_, err := cache.One(ctx)
		assert.ErrorIs(t, err, ErrScopeWithoutIdentity)
		_, err = cache.Many(ctx)
		assert.ErrorIs(t, err, ErrScopeWithoutIdentity)
		assert.ErrorIs(t, cache.Set(ctx, one), ErrScopeWithoutIdentity)
		assert.ErrorIs(t, cache.Del(ctx), ErrScopeWithoutIdentity)
	})
}
