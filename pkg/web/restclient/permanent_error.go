package restclient

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"

	"golang.org/x/net/http/httpguts"
)

const maxRedirects = 10

var (
	errTooManyRedirects = fmt.Errorf("stopped after %d redirects", maxRedirects)
	errInvalidRequest   = errors.New("invalid request")
)

// newCheckRedirect applies the default limit of net/http, returning an error that can be
// recognized: following the same redirects again would only multiply the requests. When the
// client propagates the authentication context, it also keeps it from reaching another host.
func newCheckRedirect(propagateAuthContext bool) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errTooManyRedirects
		}

		if propagateAuthContext {
			removeAuthContextFromOtherHost(req, via)
		}

		return nil
	}
}

// validateRequest finds the mistakes that make net/http refuse to send a request. It reports
// them with errors that are not typed, so they are checked before the call.
func validateRequest(req *http.Request) error {
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return fmt.Errorf("%w: unsupported protocol scheme %q", errInvalidRequest, req.URL.Scheme)
	}

	if req.URL.Host == "" {
		return fmt.Errorf("%w: no host in url", errInvalidRequest)
	}

	for name, values := range req.Header {
		if !httpguts.ValidHeaderFieldName(name) {
			return fmt.Errorf("%w: invalid header name %q", errInvalidRequest, name)
		}

		for _, value := range values {
			// the value is left out of the message because it may be a credential
			if !httpguts.ValidHeaderFieldValue(value) {
				return fmt.Errorf("%w: invalid value for header %q", errInvalidRequest, name)
			}
		}
	}

	return nil
}

// isPermanentError reports whether a transport error would happen again in every attempt,
// because it comes from the configuration of the client or of the server. A host that is not
// found is not one of them: it is common while a service restarts.
func isPermanentError(err error) bool {
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return true
	}

	return errors.Is(err, errTooManyRedirects) || errors.Is(err, http.ErrSchemeMismatch)
}
