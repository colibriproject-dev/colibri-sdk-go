package restclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/security"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sentHeaders records the headers of every request a test server receives.
type sentHeaders struct {
	requests []http.Header
}

func (s *sentHeaders) handler(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.requests = append(s.requests, r.Header.Clone())
		next(w, r)
	}
}

func ok(w http.ResponseWriter, _ *http.Request) {
	_, _ = w.Write([]byte(`{}`))
}

func newHeadersServer(t *testing.T, next http.HandlerFunc) (*httptest.Server, *sentHeaders) {
	t.Helper()

	sent := &sentHeaders{}
	server := httptest.NewServer(sent.handler(next))
	t.Cleanup(server.Close)

	return server, sent
}

func callWithAuth(ctx context.Context, url string, propagate bool, headers map[string]string) error {
	return Request[any, any]{
		Ctx: ctx,
		Client: NewRestClient(&RestClientConfig{
			Name:                 "auth-context",
			BaseURL:              url,
			Timeout:              5,
			Retries:              2,
			PropagateAuthContext: propagate,
		}),
		HttpMethod: http.MethodGet,
		Headers:    headers,
	}.Call().Error()
}

func assertAuthHeaders(t *testing.T, header http.Header, tenant, user []string) {
	t.Helper()

	assert.Equal(t, tenant, header.Values(security.TenantIDHeader))
	assert.Equal(t, user, header.Values(security.UserIDHeader))
}

func TestPropagateAuthContext(t *testing.T) {
	full := security.NewAuthenticationContext("tenant", "user")
	tenant, user := []string{"tenant"}, []string{"user"}

	for name, tc := range map[string]struct {
		propagate    bool
		auth         *security.AuthenticationContext
		headers      map[string]string
		tenant, user []string
	}{
		"send nothing when off":              {auth: full},
		"send tenant and user when on":       {propagate: true, auth: full, tenant: tenant, user: user},
		"send nothing without a context":     {propagate: true},
		"send only the tenant":               {propagate: true, auth: security.NewAuthenticationContext("tenant", ""), tenant: tenant},
		"send only the user":                 {propagate: true, auth: security.NewAuthenticationContext("", "user"), user: user},
		"send nothing with an empty context": {propagate: true, auth: security.NewAuthenticationContext("", "")},
		"keep explicit headers when off": {
			auth: full, headers: map[string]string{security.TenantIDHeader: "other"}, tenant: []string{"other"},
		},
		"prefer an explicit header": {
			propagate: true, auth: full, headers: map[string]string{security.TenantIDHeader: "other"},
			tenant: []string{"other"}, user: user,
		},
		"prefer an explicit header in lower case": {
			propagate: true, auth: full, headers: map[string]string{"x-user-id": "other"},
			tenant: tenant, user: []string{"other"},
		},
		"prefer an explicit empty header": {
			propagate: true, auth: full, headers: map[string]string{security.UserIDHeader: ""},
			tenant: tenant, user: []string{""},
		},
	} {
		t.Run("Should "+name, func(t *testing.T) {
			server, sent := newHeadersServer(t, ok)
			ctx := t.Context()
			if tc.auth != nil {
				ctx = tc.auth.SetInContext(ctx)
			}

			require.NoError(t, callWithAuth(ctx, server.URL, tc.propagate, tc.headers))
			require.Len(t, sent.requests, 1)
			assertAuthHeaders(t, sent.requests[0], tc.tenant, tc.user)
		})
	}

	t.Run("Should send tenant and user in every attempt", func(t *testing.T) {
		server, sent := newHeadersServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		})

		require.Error(t, callWithAuth(full.SetInContext(t.Context()), server.URL, true, nil))
		require.Len(t, sent.requests, 3)
		for _, header := range sent.requests {
			assertAuthHeaders(t, header, tenant, user)
		}
	})

	t.Run("Should not send a request with an invalid id", func(t *testing.T) {
		server, sent := newHeadersServer(t, ok)
		ctx := security.NewAuthenticationContext("tenant\nX-Admin: true", "user").SetInContext(t.Context())

		require.ErrorIs(t, callWithAuth(ctx, server.URL, true, nil), errInvalidRequest)
		assert.Empty(t, sent.requests)
	})
}

func TestPropagateAuthContextOnRedirect(t *testing.T) {
	ctx := func(t *testing.T) context.Context {
		return security.NewAuthenticationContext("tenant", "user").SetInContext(t.Context())
	}
	tenant, user := []string{"tenant"}, []string{"user"}
	explicit := map[string]string{security.TenantIDHeader: "tenant", security.UserIDHeader: "user", "X-Other": "other"}

	t.Run("Should keep tenant and user on the same host", func(t *testing.T) {
		server, sent := newHeadersServer(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/final" {
				http.Redirect(w, r, "/final", http.StatusFound)
				return
			}
			ok(w, r)
		})

		require.NoError(t, callWithAuth(ctx(t), server.URL, true, nil))
		require.Len(t, sent.requests, 2)
		assertAuthHeaders(t, sent.requests[1], tenant, user)
	})

	for name, tc := range map[string]struct {
		propagate    bool
		headers      map[string]string
		tenant, user []string
	}{
		"remove tenant and user":               {propagate: true},
		"remove explicit tenant and user":      {propagate: true, headers: explicit},
		"not change explicit headers when off": {headers: explicit, tenant: tenant, user: user},
	} {
		t.Run("Should "+name+" on another host", func(t *testing.T) {
			other, otherSent := newHeadersServer(t, ok)
			server, sent := newHeadersServer(t, func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, other.URL, http.StatusFound)
			})

			require.NoError(t, callWithAuth(ctx(t), server.URL, tc.propagate, tc.headers))
			require.Len(t, sent.requests, 1)
			assertAuthHeaders(t, sent.requests[0], tenant, user)
			require.Len(t, otherSent.requests, 1)
			assertAuthHeaders(t, otherSent.requests[0], tc.tenant, tc.user)
			assert.Equal(t, tc.headers["X-Other"], otherSent.requests[0].Get("X-Other"))
		})
	}

	t.Run("Should not send tenant and user again when another host redirects back", func(t *testing.T) {
		var server *httptest.Server
		other, otherSent := newHeadersServer(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, server.URL+"/final", http.StatusFound)
		})
		server, sent := newHeadersServer(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/final" {
				http.Redirect(w, r, other.URL, http.StatusFound)
				return
			}
			ok(w, r)
		})

		require.NoError(t, callWithAuth(ctx(t), server.URL, true, nil))
		require.Len(t, otherSent.requests, 1)
		assertAuthHeaders(t, otherSent.requests[0], nil, nil)
		require.Len(t, sent.requests, 2)
		assertAuthHeaders(t, sent.requests[1], nil, nil)
	})
}
