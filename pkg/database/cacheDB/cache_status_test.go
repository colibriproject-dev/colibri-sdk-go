package cacheDB

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCacheStatus(t *testing.T) {
	test.InitializeCacheDBTest()
	Initialize()

	user := userCached{Id: 1, Name: "User 1"}
	const userJSON = `{"Id":1,"Name":"User 1"}`
	newCache := func(t *testing.T) *Cache[userCached] {
		return NewCache[userCached](fmt.Sprintf("%s-%d", t.Name(), time.Now().UnixNano()), time.Minute)
	}
	stored := func(t *testing.T, cache *Cache[userCached]) string {
		t.Helper()
		entry, err := instance.Get(t.Context(), cache.getNamePrefixed()).Result()
		require.NoError(t, err)
		return entry
	}

	t.Run("Should store only the JSON with status 200", func(t *testing.T) {
		cache := newCache(t)
		require.NoError(t, cache.Set(t.Context(), user))
		assert.Equal(t, userJSON, stored(t, cache))
		require.NoError(t, cache.SetWithStatus(t.Context(), user, http.StatusOK))
		assert.Equal(t, userJSON, stored(t, cache))
	})

	t.Run("Should store and remove another status with the item", func(t *testing.T) {
		cache := newCache(t)
		require.NoError(t, cache.SetWithStatus(t.Context(), user, http.StatusCreated))
		assert.Equal(t, "colibri:status=201\n"+userJSON, stored(t, cache))

		one, status, err := cache.OneWithStatus(t.Context())
		require.NoError(t, err)
		assert.Equal(t, &user, one)
		assert.Equal(t, http.StatusCreated, status)

		one, err = cache.One(t.Context())
		require.NoError(t, err)
		assert.Equal(t, &user, one)

		require.NoError(t, cache.Del(t.Context()))
		one, status, err = cache.OneWithStatus(t.Context())
		require.NoError(t, err)
		assert.Nil(t, one)
		assert.Zero(t, status)
	})

	t.Run("Should read a list stored with status", func(t *testing.T) {
		cache := newCache(t)
		require.NoError(t, cache.SetWithStatus(t.Context(), []userCached{user}, http.StatusCreated))

		many, err := cache.Many(t.Context())
		require.NoError(t, err)
		assert.Equal(t, []userCached{user}, many)
	})

	t.Run("Should return 200 for an entry of a previous version", func(t *testing.T) {
		cache := newCache(t)
		require.NoError(t, instance.Set(t.Context(), cache.getNamePrefixed(), userJSON, time.Minute).Err())

		one, status, err := cache.OneWithStatus(t.Context())
		require.NoError(t, err)
		assert.Equal(t, &user, one)
		assert.Equal(t, http.StatusOK, status)
	})

	t.Run("Should not return an item when the JSON is null", func(t *testing.T) {
		cache := newCache(t)
		require.NoError(t, cache.SetWithStatus(t.Context(), nil, http.StatusNoContent))

		one, status, err := cache.OneWithStatus(t.Context())
		require.NoError(t, err)
		assert.Nil(t, one)
		assert.Zero(t, status)
	})

	t.Run("Should not store an invalid status", func(t *testing.T) {
		cache := newCache(t)
		assert.Error(t, cache.SetWithStatus(t.Context(), user, 0))
		one, err := cache.One(t.Context())
		require.NoError(t, err)
		assert.Nil(t, one)
	})

	for _, prefix := range []string{"colibri:status=", "colibri:status=abc\n", "colibri:status=99\n", "colibri:status=201"} {
		t.Run(fmt.Sprintf("Should return an error for the entry %q", prefix), func(t *testing.T) {
			cache := newCache(t)
			require.NoError(t, instance.Set(t.Context(), cache.getNamePrefixed(), prefix+userJSON, time.Minute).Err())

			_, _, err := cache.OneWithStatus(t.Context())
			assert.Error(t, err)
			_, err = cache.One(t.Context())
			assert.Error(t, err)
			_, err = cache.Many(t.Context())
			assert.Error(t, err)
		})
	}
}
