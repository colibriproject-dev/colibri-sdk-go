package restclient

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countingTransport counts the attempts that reach the network.
type countingTransport struct {
	next  http.RoundTripper
	calls atomic.Int32
}

func (c *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.calls.Add(1)
	return c.next.RoundTrip(req)
}

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func respond(req *http.Request, status int, body string) (*http.Response, error) {
	return &http.Response{
		StatusCode:    status,
		Header:        http.Header{},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}, nil
}

// respondInterrupted returns a success response whose body fails with err after the first bytes.
func respondInterrupted(req *http.Request, err error) (*http.Response, error) {
	resp, _ := respond(req, http.StatusOK, "")
	resp.ContentLength = 100
	resp.Body = io.NopCloser(io.MultiReader(strings.NewReader(`{"id":`), iotest.ErrReader(err)))

	return resp, nil
}

func respondWith(status int, body string) roundTripFunc {
	return func(req *http.Request) (*http.Response, error) {
		return respond(req, status, body)
	}
}

// newRetryTestClient replaces the network with next, so that tests can run on the fake clock
// of synctest. Call it outside the synctest bubble: the circuit breaker starts a goroutine
// that never ends, which the bubble would report as a deadlock.
func newRetryTestClient(retries uint8, sleep uint, next roundTripFunc) (*RestClient, *countingTransport) {
	client := NewRestClient(&RestClientConfig{
		Name:                "retry",
		BaseURL:             "http://retry.test",
		Timeout:             1,
		Retries:             retries,
		RetrySleepInSeconds: sleep,
	})
	transport := &countingTransport{next: next}
	client.client.Transport = transport

	return client, transport
}

func TestRetryAttemptsAndWait(t *testing.T) {
	t.Run("Should wait between attempts but not after the last one", func(t *testing.T) {
		client, transport := newRetryTestClient(2, 3, respondWith(http.StatusServiceUnavailable, ""))

		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			response := Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call()

			assert.Equal(t, http.StatusServiceUnavailable, response.StatusCode())
			assert.EqualValues(t, 3, transport.calls.Load())
			assert.Equal(t, 6*time.Second, time.Since(start))
		})
	})

	t.Run("Should stop at the first success", func(t *testing.T) {
		calls := 0
		client, transport := newRetryTestClient(3, 1, func(req *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return respond(req, http.StatusServiceUnavailable, "")
			}
			return respond(req, http.StatusOK, `{"id":1}`)
		})

		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			response := Request[userResponseTestStruct, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call()

			require.NoError(t, response.Error())
			assert.Equal(t, http.StatusOK, response.StatusCode())
			assert.Equal(t, uint(1), response.SuccessBody().ID)
			assert.EqualValues(t, 2, transport.calls.Load())
			assert.Equal(t, time.Second, time.Since(start))
		})
	})

	t.Run("Should neither retry nor wait without retries", func(t *testing.T) {
		client, transport := newRetryTestClient(0, 1, respondWith(http.StatusServiceUnavailable, ""))

		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call()

			assert.EqualValues(t, 1, transport.calls.Load())
			assert.Zero(t, time.Since(start))
		})
	})

	t.Run("Should finish with the maximum number of retries", func(t *testing.T) {
		client, transport := newRetryTestClient(255, 0, respondWith(http.StatusServiceUnavailable, ""))

		Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call()

		assert.EqualValues(t, 256, transport.calls.Load())
	})
}

func TestRetryPolicy(t *testing.T) {
	for method, expected := range map[string]int32{
		http.MethodGet:     2,
		http.MethodHead:    2,
		http.MethodOptions: 2,
		http.MethodTrace:   2,
		http.MethodPost:    1,
		http.MethodPut:     1,
		http.MethodPatch:   1,
		http.MethodDelete:  1,
	} {
		t.Run("method "+method, func(t *testing.T) {
			client, transport := newRetryTestClient(1, 0, respondWith(http.StatusServiceUnavailable, ""))

			Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: method}.Call()

			assert.Equal(t, expected, transport.calls.Load())
		})
	}

	for status, expected := range map[int]int32{
		http.StatusRequestTimeout:      2,
		http.StatusTooManyRequests:     2,
		http.StatusInternalServerError: 2,
		http.StatusBadGateway:          2,
		http.StatusServiceUnavailable:  2,
		http.StatusGatewayTimeout:      2,
		http.StatusBadRequest:          1,
		http.StatusUnauthorized:        1,
		http.StatusNotFound:            1,
		http.StatusConflict:            1,
		http.StatusNotImplemented:      1,
	} {
		t.Run("status "+http.StatusText(status), func(t *testing.T) {
			client, transport := newRetryTestClient(1, 0, respondWith(status, `{"message":"failed"}`))

			response := Request[any, userResponseErrorTestStruct]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call()

			assert.Equal(t, status, response.StatusCode())
			assert.Equal(t, expected, transport.calls.Load())
		})
	}

	t.Run("Should retry a transport error", func(t *testing.T) {
		client, transport := newRetryTestClient(2, 0, func(*http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused")
		})

		response := Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call()

		assert.ErrorContains(t, response.Error(), "connection refused")
		assert.EqualValues(t, 3, transport.calls.Load())
	})

	t.Run("Should retry an attempt that times out", func(t *testing.T) {
		client, transport := newRetryTestClient(1, 1, func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, req.Context().Err()
		})

		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			response := Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call()

			assert.Error(t, response.Error())
			assert.EqualValues(t, 2, transport.calls.Load())
			assert.Equal(t, 3*time.Second, time.Since(start))
		})
	})

	t.Run("Should send a multipart request once, with the full file", func(t *testing.T) {
		// GET, so that it is the multipart body that prevents the retry and not the method.
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			var files []string
			client, _ := newRetryTestClient(2, 0, func(req *http.Request) (*http.Response, error) {
				reader, err := req.MultipartReader()
				if err != nil {
					return nil, err
				}
				part, err := reader.NextPart()
				if err != nil {
					return nil, err
				}
				content, err := io.ReadAll(part)
				if err != nil {
					return nil, err
				}
				files = append(files, string(content))
				return respond(req, http.StatusServiceUnavailable, "")
			})

			Request[any, any]{
				Ctx: t.Context(), Client: client, HttpMethod: method,
				MultipartFields: map[string]any{"file": MultipartFile{FileName: "f.txt", File: strings.NewReader("content")}},
			}.Call()

			assert.Equal(t, []string{"content"}, files, method)
		}
	})

	// The truncated document ends in io.ErrUnexpectedEOF, the same error of a dropped connection.
	for name, body := range map[string]string{"invalid": "not json", "truncated": `{"id":`} {
		t.Run("Should not retry a complete success response with an "+name+" body", func(t *testing.T) {
			client, transport := newRetryTestClient(2, 0, respondWith(http.StatusOK, body))

			response := Request[userResponseTestStruct, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call()

			assert.ErrorContains(t, response.Error(), "could not decode response")
			assert.EqualValues(t, 1, transport.calls.Load())
		})
	}

	for method, expected := range map[string]int32{http.MethodGet: 2, http.MethodPost: 1} {
		t.Run("Should only repeat reads when the response body is interrupted: "+method, func(t *testing.T) {
			calls := 0
			client, transport := newRetryTestClient(2, 0, func(req *http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					return respondInterrupted(req, io.ErrUnexpectedEOF)
				}
				return respond(req, http.StatusOK, `{"id":1}`)
			})

			response := Request[userResponseTestStruct, any]{Ctx: t.Context(), Client: client, HttpMethod: method}.Call()

			assert.Equal(t, expected == 2, response.HasSuccess())
			assert.Equal(t, expected, transport.calls.Load())
		})
	}

	t.Run("Should not wait to retry a body that cannot be encoded", func(t *testing.T) {
		client, transport := newRetryTestClient(2, 1, respondWith(http.StatusOK, ""))

		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			response := Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet, Body: make(chan int)}.Call()

			assert.ErrorContains(t, response.Error(), "could not marshal body")
			assert.Zero(t, transport.calls.Load())
			assert.Zero(t, time.Since(start))
		})
	})
}

func TestRetryPermanentErrors(t *testing.T) {
	var hits atomic.Int32
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/", http.StatusFound)
	}))
	defer redirect.Close()
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1) })
	plain := httptest.NewServer(ok)
	defer plain.Close()
	secure := httptest.NewUnstartedServer(ok)
	secure.Config.ErrorLog = log.New(io.Discard, "", 0)
	secure.StartTLS()
	defer secure.Close()

	for _, tc := range []struct {
		name, baseURL string
		headers       map[string]string
		attempts      int32
		hits          int32
		err           string
	}{
		{name: "too many redirects", baseURL: redirect.URL, attempts: 10, hits: 10, err: "stopped after 10 redirects"},
		{name: "rejected certificate", baseURL: secure.URL, attempts: 1, err: "failed to verify certificate"},
		{name: "https to an http port", baseURL: strings.Replace(plain.URL, "http:", "https:", 1), attempts: 1, err: "HTTP response to HTTPS client"},
		{name: "empty base url", baseURL: "", err: "unsupported protocol scheme"},
		{name: "unsupported scheme", baseURL: "ftp://retry.test", err: "unsupported protocol scheme"},
		{name: "url without host", baseURL: "http://", err: "no host"},
		{name: "malformed url", baseURL: "http://retry test", err: "invalid character"},
		{name: "invalid header name", baseURL: plain.URL, headers: map[string]string{"X A": "a"}, err: "invalid header name"},
		{name: "invalid header value", baseURL: plain.URL, headers: map[string]string{"X-A": "secret\n"}, err: "invalid value for header"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits.Store(0)
			client := NewRestClient(&RestClientConfig{Name: "permanent", BaseURL: tc.baseURL, Timeout: 5, Retries: 2})
			transport := &countingTransport{next: client.client.Transport}
			client.client.Transport = transport

			response := Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet, Path: "/", Headers: tc.headers}.Call()

			require.ErrorContains(t, response.Error(), tc.err)
			assert.NotContains(t, response.Error().Error(), "secret")
			assert.Equal(t, http.StatusInternalServerError, response.StatusCode())
			assert.Equal(t, tc.attempts, transport.calls.Load())
			assert.Equal(t, tc.hits, hits.Load())
		})
	}

	t.Run("a host that is not found is retried", func(t *testing.T) {
		client, transport := newRetryTestClient(2, 0, func(*http.Request) (*http.Response, error) {
			return nil, &net.DNSError{Err: "no such host", Name: "retry.test", IsNotFound: true}
		})

		Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call()

		assert.EqualValues(t, 3, transport.calls.Load())
	})
}

func TestRetryStops(t *testing.T) {
	t.Run("Should stop waiting when the context ends and return the last response", func(t *testing.T) {
		client, transport := newRetryTestClient(2, 60, respondWith(http.StatusServiceUnavailable, ""))

		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			start := time.Now()
			response := Request[any, any]{Ctx: ctx, Client: client, HttpMethod: http.MethodGet}.Call()

			assert.Equal(t, http.StatusServiceUnavailable, response.StatusCode())
			assert.EqualValues(t, 1, transport.calls.Load())
			assert.Equal(t, 5*time.Second, time.Since(start))
		})
	})

	t.Run("Should not retry when the context ends during an attempt", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		client, transport := newRetryTestClient(2, 0, func(req *http.Request) (*http.Response, error) {
			cancel()
			return nil, req.Context().Err()
		})

		response := Request[any, any]{Ctx: ctx, Client: client, HttpMethod: http.MethodGet}.Call()

		assert.ErrorIs(t, response.Error(), context.Canceled)
		assert.EqualValues(t, 1, transport.calls.Load())
	})

	t.Run("Should not retry when the context ends while reading the response body", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		client, transport := newRetryTestClient(2, 0, func(req *http.Request) (*http.Response, error) {
			cancel()
			return respondInterrupted(req, context.Canceled)
		})

		response := Request[userResponseTestStruct, any]{Ctx: ctx, Client: client, HttpMethod: http.MethodGet}.Call()

		assert.ErrorIs(t, response.Error(), context.Canceled)
		assert.EqualValues(t, 1, transport.calls.Load())
	})

	t.Run("Should stop when the circuit breaker opens", func(t *testing.T) {
		client, transport := newRetryTestClient(20, 1, func(*http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused")
		})

		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			response := Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call()

			assert.ErrorContains(t, response.Error(), errServiceNotAvailable)
			assert.EqualValues(t, 5, transport.calls.Load())
			assert.Equal(t, 5*time.Second, time.Since(start))
		})
	})
}
