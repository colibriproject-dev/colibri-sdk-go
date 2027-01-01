package restclient

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/config"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/security"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/database/cacheDB"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newCountingClient returns a client of a service that answers each request with a new number.
func newCountingClient(t *testing.T) (*RestClient, *atomic.Int64) {
	t.Helper()

	calls := &atomic.Int64{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, calls.Add(1))
	}))
	t.Cleanup(server.Close)

	return NewRestClient(&RestClientConfig{Name: "cache-per-request", BaseURL: server.URL, Timeout: 5}), calls
}

// newUniqueCache returns a cache that a previous run did not fill.
func newUniqueCache(t *testing.T) *cacheDB.Cache[int] {
	t.Helper()

	return cacheDB.NewCache[int](fmt.Sprintf("%s-%d", t.Name(), time.Now().UnixNano()), time.Minute)
}

func assertAnswer(t *testing.T, request Request[int, any], expected int, cached bool) {
	t.Helper()

	response := request.Call()
	require.NoError(t, response.Error())
	require.NotNil(t, response.SuccessBody())
	assert.Equal(t, expected, *response.SuccessBody())
	assert.Equal(t, cached, response.FromCache())
	assert.Equal(t, http.StatusOK, response.StatusCode())
}

func TestCachePerRequest(t *testing.T) {
	cacheDB.Initialize()

	type user struct {
		Name string `json:"name"`
	}

	for name, tc := range map[string]struct{ first, second Request[int, any] }{
		"methods": {
			Request[int, any]{HttpMethod: http.MethodGet, Path: "/1"},
			Request[int, any]{HttpMethod: http.MethodDelete, Path: "/1"},
		},
		"paths": {
			Request[int, any]{HttpMethod: http.MethodGet, Path: "/1"},
			Request[int, any]{HttpMethod: http.MethodGet, Path: "/2"},
		},
		"queries": {
			Request[int, any]{HttpMethod: http.MethodGet, Path: "/?page=1"},
			Request[int, any]{HttpMethod: http.MethodGet, Path: "/?page=2"},
		},
		"struct bodies": {
			Request[int, any]{HttpMethod: http.MethodPost, Body: user{"a"}},
			Request[int, any]{HttpMethod: http.MethodPost, Body: user{"b"}},
		},
		"text bodies": {
			Request[int, any]{HttpMethod: http.MethodPost, Body: "a"},
			Request[int, any]{HttpMethod: http.MethodPost, Body: "b"},
		},
		"requests with and without body": {
			Request[int, any]{HttpMethod: http.MethodPost},
			Request[int, any]{HttpMethod: http.MethodPost, Body: "a"},
		},
	} {
		t.Run("Should separate "+name+" and remove one entry", func(t *testing.T) {
			client, _ := newCountingClient(t)
			cache := newUniqueCache(t).PerRequest()
			first, second := tc.first, tc.second
			first.Ctx, first.Client, first.Cache = t.Context(), client, cache
			second.Ctx, second.Client, second.Cache = t.Context(), client, cache

			assertAnswer(t, first, 1, false)
			assertAnswer(t, second, 2, false)
			assertAnswer(t, first, 1, true)
			assertAnswer(t, second, 2, true)

			require.NoError(t, first.DelCache())
			assertAnswer(t, second, 2, true)
			assertAnswer(t, first, 3, false)
		})
	}

	t.Run("Should separate base URLs", func(t *testing.T) {
		firstClient, firstCalls := newCountingClient(t)
		secondClient, secondCalls := newCountingClient(t)
		cache := newUniqueCache(t).PerRequest()

		for _, client := range []*RestClient{firstClient, secondClient} {
			request := Request[int, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet, Path: "/1", Cache: cache}
			assertAnswer(t, request, 1, false)
			assertAnswer(t, request, 1, true)
		}
		assert.EqualValues(t, 1, firstCalls.Load())
		assert.EqualValues(t, 1, secondCalls.Load())
	})

	t.Run("Should work with tenants, users and explicit headers", func(t *testing.T) {
		client, _ := newCountingClient(t)
		request := func(cache *cacheDB.Cache[int], tenant, user, path string) Request[int, any] {
			return Request[int, any]{
				Ctx:    security.NewAuthenticationContext(tenant, user).SetInContext(t.Context()),
				Client: client, HttpMethod: http.MethodGet, Path: path, Cache: cache,
			}
		}

		perTenant := newUniqueCache(t).PerTenant().PerRequest()
		assertAnswer(t, request(perTenant, "a", "u", "/1"), 1, false)
		assertAnswer(t, request(perTenant, "a", "u", "/2"), 2, false)
		assertAnswer(t, request(perTenant, "b", "u", "/1"), 3, false)
		assertAnswer(t, request(perTenant, "a", "v", "/1"), 1, true)

		withHeader := request(perTenant, "a", "u", "/1")
		withHeader.Headers = map[string]string{"x-tenant-id": "b"}
		require.NoError(t, withHeader.DelCache())
		assertAnswer(t, request(perTenant, "a", "u", "/1"), 1, true)
		assertAnswer(t, request(perTenant, "b", "u", "/1"), 4, false)

		perUser := newUniqueCache(t).PerRequest().PerUser()
		assertAnswer(t, request(perUser, "a", "u", "/1"), 5, false)
		assertAnswer(t, request(perUser, "a", "v", "/1"), 6, false)
		assertAnswer(t, request(perUser, "a", "u", "/1"), 5, true)

		assert.ErrorIs(t, request(perTenant, "", "u", "/1").DelCache(), cacheDB.ErrScopeWithoutIdentity)
	})

	t.Run("Should always send multipart requests with the whole file", func(t *testing.T) {
		var files []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if file, _, err := r.FormFile("file"); err == nil {
				content, _ := io.ReadAll(file)
				files = append(files, string(content))
			}
			_, _ = fmt.Fprint(w, len(files))
		}))
		t.Cleanup(server.Close)
		client := NewRestClient(&RestClientConfig{Name: "cache-multipart", BaseURL: server.URL, Timeout: 5})
		cache := newUniqueCache(t).PerRequest()

		for i := range 2 {
			request := Request[int, any]{
				Ctx: t.Context(), Client: client, HttpMethod: http.MethodPost, Cache: cache,
				MultipartFields: map[string]any{"file": MultipartFile{FileName: "a.txt", File: strings.NewReader("content")}},
			}
			assert.ErrorIs(t, request.DelCache(), cacheDB.ErrRequestRequired)
			assertAnswer(t, request, i+1, false)
		}
		assert.Equal(t, []string{"content", "content"}, files)
	})

	t.Run("Should not have the body nor the URL readable in the key", func(t *testing.T) {
		client, _ := newCountingClient(t)
		name := fmt.Sprintf("readable-%d", time.Now().UnixNano())
		assertAnswer(t, Request[int, any]{
			Ctx: t.Context(), Client: client, HttpMethod: http.MethodPost, Path: "/?q=my-query", Body: user{"my-secret"},
			Cache: cacheDB.NewCache[int](name, time.Minute).PerRequest(),
		}, 1, false)

		redisClient := redis.NewClient(&redis.Options{Addr: config.CACHE_URI, Password: config.CACHE_PASSWORD})
		t.Cleanup(func() { _ = redisClient.Close() })
		keys, err := redisClient.Keys(t.Context(), "*"+name+"*").Result()
		require.NoError(t, err)
		require.Len(t, keys, 1)
		assert.Regexp(t, "::"+name+"::request:[0-9a-f]{64}$", keys[0])
	})

	t.Run("Should keep one entry for all requests without PerRequest", func(t *testing.T) {
		client, _ := newCountingClient(t)
		cache := newUniqueCache(t)
		first := Request[int, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet, Path: "/1", Cache: cache}
		second := first
		second.Path = "/2"

		assertAnswer(t, first, 1, false)
		assertAnswer(t, second, 1, true)
		require.NoError(t, second.DelCache())
		assertAnswer(t, first, 2, false)
	})

	t.Run("Should return an error when the entry cannot be identified", func(t *testing.T) {
		client, calls := newCountingClient(t)
		request := Request[int, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodPost}

		assert.EqualError(t, request.DelCache(), requestCacheIsEmpty)
		assert.EqualError(t, Request[int, any]{Ctx: t.Context()}.DelCache(), requestClientIsEmpty)

		request.Cache, request.Body = newUniqueCache(t).PerRequest(), make(chan int)
		assert.ErrorContains(t, request.DelCache(), "could not marshal body")
		assert.ErrorContains(t, request.Call().Error(), "could not marshal body")
		assert.Zero(t, calls.Load())
	})
}
