package restclient

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/security"
)

// addAuthContextInRequest sends the tenant and user of the request context, if there are any.
// It must run after the headers of the caller are set, because they take precedence.
func addAuthContextInRequest(req *http.Request) {
	authCtx := security.GetAuthenticationContext(req.Context())
	if authCtx == nil {
		return
	}

	addHeaderIfAbsent(req.Header, security.TenantIDHeader, authCtx.GetTenantID())
	addHeaderIfAbsent(req.Header, security.UserIDHeader, authCtx.GetUserID())
}

// addHeaderIfAbsent sets a header that has a value and was not set yet. An empty header counts
// as set: it is how the caller leaves an id out of a single request.
func addHeaderIfAbsent(header http.Header, name, value string) {
	if value != "" && len(header.Values(name)) == 0 {
		header.Set(name, value)
	}
}

// contextWithSentIDs returns the context for the cache of a request. A tenant or user in the
// headers of the caller replaces the one in the context, as in the request that is sent, so that
// a response is never stored in the entry of another tenant or user.
func contextWithSentIDs(ctx context.Context, headers map[string]string) context.Context {
	var sent security.AuthenticationContext
	if authCtx := security.GetAuthenticationContext(ctx); authCtx != nil {
		sent = *authCtx
	}

	for name, value := range headers {
		switch http.CanonicalHeaderKey(name) {
		case security.TenantIDHeader:
			sent.TenantID = value
		case security.UserIDHeader:
			sent.UserID = value
		}
	}

	return sent.SetInContext(ctx)
}

// removeAuthContextFromOtherHost removes the tenant and user from a redirect once the chain has
// gone through another host or port. net/http copies the headers of the first request to every
// redirect and removes only the sensitive ones it knows, such as Authorization.
func removeAuthContextFromOtherHost(req *http.Request, via []*http.Request) {
	leftHost := slices.ContainsFunc(via, func(previous *http.Request) bool {
		return !strings.EqualFold(previous.URL.Host, req.URL.Host)
	})
	if leftHost {
		req.Header.Del(security.TenantIDHeader)
		req.Header.Del(security.UserIDHeader)
	}
}
