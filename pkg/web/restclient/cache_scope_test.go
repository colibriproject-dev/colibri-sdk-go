package restclient

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/security"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/database/cacheDB"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScopedCache(t *testing.T) {
	cacheDB.Initialize()

	type call struct {
		auth    *security.AuthenticationContext
		headers map[string]string
		served  string // tenant/user the response was made for
		cached  bool
	}
	auth := security.NewAuthenticationContext
	perTenant, perUser := (*cacheDB.Cache[string]).PerTenant, (*cacheDB.Cache[string]).PerUser
	shared := func(cache *cacheDB.Cache[string]) *cacheDB.Cache[string] { return cache }

	for name, tc := range map[string]struct {
		scope func(*cacheDB.Cache[string]) *cacheDB.Cache[string]
		calls []call
	}{
		"separate tenants": {perTenant, []call{
			{auth: auth("a", "u"), served: "a/u"},
			{auth: auth("b", "u"), served: "b/u"},
			{auth: auth("a", "v"), served: "a/u", cached: true},
			{auth: auth("b", "u"), served: "b/u", cached: true},
		}},
		"separate users": {perUser, []call{
			{auth: auth("a", "u"), served: "a/u"},
			{auth: auth("a", "v"), served: "a/v"},
			{auth: auth("b", "u"), served: "b/u"},
			{auth: auth("a", "u"), served: "a/u", cached: true},
		}},
		"use the explicit header instead of the context": {perTenant, []call{
			{auth: auth("a", "u"), headers: map[string]string{"x-tenant-id": "b"}, served: "b/u"},
			{auth: auth("a", "u"), served: "a/u"},
			{auth: auth("b", "u"), served: "b/u", cached: true},
		}},
		"use explicit headers without a context": {perUser, []call{
			{headers: map[string]string{"X-Tenant-Id": "a", "x-user-id": "u"}, served: "a/u"},
			{headers: map[string]string{"X-Tenant-Id": "b", "x-user-id": "u"}, served: "b/u"},
			{auth: auth("a", "u"), served: "a/u", cached: true},
		}},
		"skip the cache without identity": {perTenant, []call{
			{served: "/"},
			{served: "/"},
			{auth: auth("", "u"), served: "/u"},
			{auth: auth("", "v"), served: "/v"},
		}},
		"skip the cache when an empty header removes the tenant": {perTenant, []call{
			{auth: auth("a", "u"), served: "a/u"},
			{auth: auth("a", "u"), headers: map[string]string{"X-Tenant-Id": ""}, served: "/u"},
			{auth: auth("a", "u"), served: "a/u", cached: true},
		}},
		"share the entry without scope": {shared, []call{
			{auth: auth("a", "u"), served: "a/u"},
			{auth: auth("b", "v"), served: "a/u", cached: true},
			{served: "a/u", cached: true},
		}},
	} {
		t.Run("Should "+name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = fmt.Fprintf(w, "%q", r.Header.Get(security.TenantIDHeader)+"/"+r.Header.Get(security.UserIDHeader))
			}))
			t.Cleanup(server.Close)
			client := NewRestClient(&RestClientConfig{Name: "scoped-cache", BaseURL: server.URL, Timeout: 5, PropagateAuthContext: true})
			// the time makes the name unique, so that a previous run does not interfere
			cache := tc.scope(cacheDB.NewCache[string](fmt.Sprintf("%s-%d", t.Name(), time.Now().UnixNano()), time.Minute))

			for i, call := range tc.calls {
				ctx := t.Context()
				if call.auth != nil {
					ctx = call.auth.SetInContext(ctx)
				}

				response := Request[string, any]{
					Ctx: ctx, Client: client, HttpMethod: http.MethodGet, Cache: cache, Headers: call.headers,
				}.Call()

				require.NoError(t, response.Error())
				require.NotNil(t, response.SuccessBody())
				assert.Equal(t, call.served, *response.SuccessBody(), "call %d", i)
				assert.Equal(t, call.cached, response.FromCache(), "call %d", i)
				assert.Equal(t, http.StatusOK, response.StatusCode(), "call %d", i)
			}
		})
	}
}
