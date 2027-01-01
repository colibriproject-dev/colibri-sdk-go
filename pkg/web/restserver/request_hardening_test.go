package restserver

import (
	"bytes"
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/security"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gzipLayers compresses the payload the given number of times.
func gzipLayers(t *testing.T, payload string, layers int) []byte {
	t.Helper()

	body := []byte(payload)
	for range layers {
		var buf bytes.Buffer
		writer := gzip.NewWriter(&buf)
		_, err := writer.Write(body)
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		body = buf.Bytes()
	}

	return body
}

// Trailers arrive after the body and proxies may forward them without the checks applied to
// headers, so they must never supply credentials (GHSA-6vf5-p244-rqhj).
func TestAuthenticationIgnoresTrailers(t *testing.T) {
	server := newAuthenticationTestServer(t, nil)

	// a real listener, so that the request goes over the wire as chunked with trailers
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = server.srv.Listener(listener, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { _ = server.srv.Shutdown() })

	credentials := http.Header{
		http.CanonicalHeaderKey(security.TenantIDHeader): {"tenant"},
		http.CanonicalHeaderKey(security.UserIDHeader):   {"user"},
	}

	cases := []struct {
		name    string
		header  http.Header
		trailer http.Header
		status  int
		body    string
	}{
		{"reject credentials sent as trailers", http.Header{}, credentials, http.StatusUnauthorized, unauthenticatedBody},
		{"accept credentials sent as headers", credentials, nil, http.StatusOK, `{"tenantId":"tenant","userId":"user"}`},
	}

	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	for _, tc := range cases {
		t.Run("Should "+tc.name, func(t *testing.T) {
			// the wrapper hides the length, which makes the client send a chunked body
			body := io.NopCloser(strings.NewReader("{}"))
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listener.Addr().String()+"/api/auth", body)
			require.NoError(t, err)
			req.Header = tc.header.Clone()
			req.Trailer = tc.trailer

			resp, err := client.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			respBody, err := io.ReadAll(resp.Body)
			require.NoError(t, err)

			assert.Equal(t, tc.status, resp.StatusCode)
			assert.JSONEq(t, tc.body, string(respBody))
		})
	}
}

// Each Content-Encoding layer costs a full decode, so a small request could allocate hundreds
// of megabytes when the number of layers has no limit (GHSA-q4h2-hmhv-3vj4).
func TestBodyContentEncodingLayers(t *testing.T) {
	const payload = "payload"

	cases := []struct {
		name    string
		layers  int
		decoded bool
	}{
		{"decode a single layer", 1, true},
		{"refuse to decode an excessive number of layers", 60, false},
	}

	for _, tc := range cases {
		t.Run("Should "+tc.name, func(t *testing.T) {
			var received string
			app := fiber.New()
			app.Post("/body", func(c fiber.Ctx) error {
				var err error
				received, err = newFiberWebContext(c).StringBody()
				return err
			})

			req, err := http.NewRequest(http.MethodPost, "/body", bytes.NewReader(gzipLayers(t, payload, tc.layers)))
			require.NoError(t, err)
			req.Header.Set("Content-Encoding", strings.TrimSuffix(strings.Repeat("gzip, ", tc.layers), ", "))

			resp, err := app.Test(req)
			require.NoError(t, err)
			defer resp.Body.Close()

			if tc.decoded {
				assert.Equal(t, http.StatusOK, resp.StatusCode)
				assert.Equal(t, payload, received)
			} else {
				assert.Equal(t, http.StatusUnsupportedMediaType, resp.StatusCode)
				assert.NotEqual(t, payload, received)
			}
		})
	}
}

func TestServeFileDoesNotExposeMissingPath(t *testing.T) {
	dir := t.TempDir()
	app := fiber.New()
	app.Get("/file", func(c fiber.Ctx) error {
		newFiberWebContext(c).ServeFile(filepath.Join(dir, "missing.txt"))
		return nil
	})

	resp, err := app.Test(newTestRequest(t, http.MethodGet, "/file"))
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.NotContains(t, string(body), dir)
	assert.NotContains(t, string(body), "missing.txt")
}
