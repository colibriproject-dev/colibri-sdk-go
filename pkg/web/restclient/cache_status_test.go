package restclient

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/security"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/database/cacheDB"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newStatusClient returns a client of a service that always answers with the status and, if the
// status allows it, a body.
func newStatusClient(t *testing.T, status int) *RestClient {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, 1)
	}))
	t.Cleanup(server.Close)

	return NewRestClient(&RestClientConfig{Name: "cache-status", BaseURL: server.URL, Timeout: 5})
}

func TestCacheKeepsStatus(t *testing.T) {
	cacheDB.Initialize()
	newRequest := func(t *testing.T) Request[int, any] {
		return Request[int, any]{
			Ctx:        security.NewAuthenticationContext("a", "u").SetInContext(t.Context()),
			HttpMethod: http.MethodPost,
		}
	}

	for name, scope := range map[string]func(*cacheDB.Cache[int]) *cacheDB.Cache[int]{
		"shared":      func(c *cacheDB.Cache[int]) *cacheDB.Cache[int] { return c },
		"per tenant":  (*cacheDB.Cache[int]).PerTenant,
		"per user":    (*cacheDB.Cache[int]).PerUser,
		"per request": (*cacheDB.Cache[int]).PerRequest,
	} {
		for _, status := range []int{http.StatusOK, http.StatusCreated} {
			t.Run(fmt.Sprintf("Should keep status %d in a cache %s", status, name), func(t *testing.T) {
				request := newRequest(t)
				request.Client, request.Cache = newStatusClient(t, status), scope(newUniqueCache(t))

				for _, fromCache := range []bool{false, true} {
					response := request.Call()
					require.NoError(t, response.Error())
					assert.Equal(t, fromCache, response.FromCache())
					assert.Equal(t, status, response.StatusCode())
					assert.True(t, response.IsSuccessfulResponse())
					assert.False(t, response.IsRedirectionMessage())
					assert.Equal(t, 1, *response.SuccessBody())
					assert.Equal(t, fromCache, response.Headers() == nil)
				}
			})
		}
	}

	t.Run("Should return 200 for an entry stored without status", func(t *testing.T) {
		request := newRequest(t)
		request.Client, request.Cache = newStatusClient(t, http.StatusCreated), newUniqueCache(t)
		require.NoError(t, request.Cache.Set(t.Context(), 2))

		response := request.Call()
		assert.True(t, response.FromCache())
		assert.Equal(t, http.StatusOK, response.StatusCode())
		assert.Equal(t, 2, *response.SuccessBody())
	})

	for _, status := range []int{http.StatusNoContent, http.StatusNotModified, http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(fmt.Sprintf("Should not be from the cache when the service answers %d", status), func(t *testing.T) {
			request := newRequest(t)
			request.Client, request.Cache = newStatusClient(t, status), newUniqueCache(t)

			for range 2 {
				response := request.Call()
				assert.False(t, response.FromCache())
				assert.Equal(t, status, response.StatusCode())
			}
		})
	}

	t.Run("Should not be from the cache when the request is invalid", func(t *testing.T) {
		assert.False(t, Request[int, any]{Ctx: t.Context()}.Call().FromCache())
	})
}
