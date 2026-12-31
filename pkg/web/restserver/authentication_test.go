package restserver

import (
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/security"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const unauthenticatedBody = `{"error":"user not authenticated"}`

type stubAuthentication struct {
	authCtx *security.AuthenticationContext
	err     error
}

func (s stubAuthentication) Apply(WebContext) (*security.AuthenticationContext, error) {
	return s.authCtx, s.err
}

// newAuthenticationTestServer builds a server with the standard middlewares and one route per
// prefix, answering with the authentication context the handler sees.
func newAuthenticationTestServer(t *testing.T, auth CustomAuthenticationMiddleware) *fiberWebServer {
	t.Helper()

	originalRoutes, originalAuth := srvRoutes, customAuth
	t.Cleanup(func() { srvRoutes, customAuth = originalRoutes, originalAuth })

	handler := func(ctx WebContext) { ctx.JsonResponse(http.StatusOK, ctx.AuthenticationContext()) }
	customAuth = auth
	srvRoutes = []Route{
		{URI: "auth", Method: http.MethodGet, Prefix: AuthenticatedApi, Function: handler},
		{URI: "auth", Method: http.MethodGet, Prefix: PublicApi, Function: handler},
		{URI: "api/auth", Method: http.MethodGet, Prefix: PrivateApi, Function: handler},
	}

	server := &fiberWebServer{}
	server.initialize()
	server.injectMiddlewares()
	server.injectRoutes()

	return server
}

func getForAuthentication(t *testing.T, server *fiberWebServer, target string, headers map[string]string) (int, string) {
	t.Helper()

	req := newTestRequest(t, http.MethodGet, target)
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	resp, err := server.srv.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp.StatusCode, string(body)
}

func TestDefaultAuthentication(t *testing.T) {
	server := newAuthenticationTestServer(t, nil)
	credentials := map[string]string{security.TenantIDHeader: "tenant", security.UserIDHeader: "user"}
	authenticatedBody := `{"tenantId":"tenant","userId":"user"}`

	cases := []struct {
		name    string
		target  string
		headers map[string]string
		status  int
		body    string
	}{
		{"reject the authenticated prefix", "/api/auth", nil, http.StatusUnauthorized, unauthenticatedBody},
		{"reject the upper case prefix", "/API/auth", nil, http.StatusUnauthorized, unauthenticatedBody},
		{"reject the mixed case prefix", "/Api/auth", nil, http.StatusUnauthorized, unauthenticatedBody},
		{"reject the encoded prefix", "/%61pi/auth", nil, http.StatusUnauthorized, unauthenticatedBody},
		{"reject the prefix in the middle of the path", "/private/api/auth", nil, http.StatusUnauthorized, unauthenticatedBody},
		{"accept credentials", "/api/auth", credentials, http.StatusOK, authenticatedBody},
		{"accept credentials on the upper case prefix", "/API/auth", credentials, http.StatusOK, authenticatedBody},
		{"accept a public route", "/public/auth", nil, http.StatusOK, "null"},
		{"ignore the prefix in the query string", "/public/auth?next=/api/auth", nil, http.StatusOK, "null"},
	}

	for _, tc := range cases {
		t.Run("Should "+tc.name, func(t *testing.T) {
			status, body := getForAuthentication(t, server, tc.target, tc.headers)
			assert.Equal(t, tc.status, status)
			assert.JSONEq(t, tc.body, body)
		})
	}
}

func TestCustomAuthentication(t *testing.T) {
	userOnly := security.NewAuthenticationContext("", "user")

	cases := []struct {
		name   string
		auth   stubAuthentication
		target string
		status int
		body   string
	}{
		{"answer with the error message", stubAuthentication{err: errors.New("token expired")}, "/api/auth", http.StatusUnauthorized, `{"error":"token expired"}`},
		{"reject a nil context on an authenticated route", stubAuthentication{}, "/api/auth", http.StatusUnauthorized, unauthenticatedBody},
		{"reject a nil context on the upper case prefix", stubAuthentication{}, "/API/auth", http.StatusUnauthorized, unauthenticatedBody},
		{"accept a nil context on a public route", stubAuthentication{}, "/public/auth", http.StatusOK, "null"},
		{"accept a context without tenant", stubAuthentication{authCtx: userOnly}, "/api/auth", http.StatusOK, `{"tenantId":"","userId":"user"}`},
	}

	for _, tc := range cases {
		t.Run("Should "+tc.name, func(t *testing.T) {
			status, body := getForAuthentication(t, newAuthenticationTestServer(t, tc.auth), tc.target, nil)
			assert.Equal(t, tc.status, status)
			assert.JSONEq(t, tc.body, body)
		})
	}
}
