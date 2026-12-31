package restclient

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestCircuitBreakerCountsServerErrors(t *testing.T) {
	for status, reached := range map[int]int32{
		http.StatusInternalServerError: 5,
		http.StatusNotImplemented:      5,
		http.StatusBadGateway:          5,
		http.StatusServiceUnavailable:  5,
		http.StatusGatewayTimeout:      5,
		http.StatusNotModified:         10,
		http.StatusBadRequest:          10,
		http.StatusNotFound:            10,
		http.StatusRequestTimeout:      10,
		http.StatusTooManyRequests:     10,
	} {
		for _, body := range []string{"", `{"message":"failed"}`, "not json"} {
			t.Run(fmt.Sprintf("status %d with body %q", status, body), func(t *testing.T) {
				client, transport := newRetryTestClient(0, 0, respondWith(status, body))

				var response ResponseData[any, userResponseErrorTestStruct]
				for range 10 {
					response = Request[any, userResponseErrorTestStruct]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call()
				}

				assert.Equal(t, reached, transport.calls.Load())
				if reached == 5 {
					assert.EqualError(t, response.Error(), errServiceNotAvailable)
				} else {
					assert.Equal(t, status, response.StatusCode())
				}
			})
		}
	}
}

func TestCircuitBreakerState(t *testing.T) {
	call := func(t *testing.T, client *RestClient, method string) ResponseData[any, any] {
		return Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: method}.Call()
	}

	t.Run("Should only open with consecutive failures", func(t *testing.T) {
		calls := 0
		client, transport := newRetryTestClient(0, 0, func(req *http.Request) (*http.Response, error) {
			calls++
			if calls%5 == 0 {
				return respond(req, http.StatusNotFound, "")
			}
			return respond(req, http.StatusServiceUnavailable, "")
		})

		for range 20 {
			call(t, client, http.MethodGet)
		}

		assert.EqualValues(t, 20, transport.calls.Load())
	})

	t.Run("Should count failures of writes, which are not retried", func(t *testing.T) {
		client, transport := newRetryTestClient(2, 0, respondWith(http.StatusServiceUnavailable, ""))

		for range 10 {
			call(t, client, http.MethodPost)
		}

		assert.EqualValues(t, 5, transport.calls.Load())
	})

	t.Run("Should count each retry", func(t *testing.T) {
		client, transport := newRetryTestClient(2, 0, respondWith(http.StatusServiceUnavailable, ""))

		assert.Equal(t, http.StatusServiceUnavailable, call(t, client, http.MethodGet).StatusCode())
		assert.EqualError(t, call(t, client, http.MethodGet).Error(), errServiceNotAvailable)
		assert.EqualValues(t, 5, transport.calls.Load())
	})

	t.Run("Should let calls through again after 10 seconds", func(t *testing.T) {
		calls := 0
		client, transport := newRetryTestClient(0, 0, func(req *http.Request) (*http.Response, error) {
			calls++
			if calls <= 5 {
				return respond(req, http.StatusServiceUnavailable, "")
			}
			return respond(req, http.StatusOK, "{}")
		})

		synctest.Test(t, func(t *testing.T) {
			for range 5 {
				call(t, client, http.MethodGet)
			}
			time.Sleep(9 * time.Second)
			assert.EqualError(t, call(t, client, http.MethodGet).Error(), errServiceNotAvailable)

			time.Sleep(2 * time.Second)
			assert.NoError(t, call(t, client, http.MethodGet).Error())
			assert.EqualValues(t, 6, transport.calls.Load())
		})
	})
}

func TestCircuitBreakerIgnoresRequestsNeverSent(t *testing.T) {
	for name, invalid := range map[string]Request[any, any]{
		"body that cannot be encoded": {HttpMethod: http.MethodPost, Body: make(chan int)},
		"unsupported multipart field": {HttpMethod: http.MethodPost, MultipartFields: map[string]any{"file": -1}},
		"unreadable multipart file": {HttpMethod: http.MethodPost, MultipartFields: map[string]any{
			"file": MultipartFile{FileName: "f.txt", File: iotest.ErrReader(errors.New("unreadable"))},
		}},
		"invalid header name":  {HttpMethod: http.MethodGet, Headers: map[string]string{"X A": "a"}},
		"invalid header value": {HttpMethod: http.MethodGet, Headers: map[string]string{"X-A": "a\nb"}},
		"invalid method":       {HttpMethod: "G T"},
		"invalid path":         {HttpMethod: http.MethodGet, Path: "/%zz"},
	} {
		// setup returns functions that make an invalid and a valid call with the same client.
		setup := func(next roundTripFunc) (sendInvalid func(*testing.T), sendValid func(*testing.T) error, transport *countingTransport) {
			client, transport := newRetryTestClient(0, 0, next)
			sendInvalid = func(t *testing.T) {
				request := invalid
				request.Ctx, request.Client = t.Context(), client
				err := request.Call().Error()
				assert.Error(t, err)
				assert.NotEqual(t, errServiceNotAvailable, err.Error())
			}
			sendValid = func(t *testing.T) error {
				return Request[any, any]{Ctx: t.Context(), Client: client, HttpMethod: http.MethodGet}.Call().Error()
			}

			return sendInvalid, sendValid, transport
		}

		t.Run("Should not open with "+name, func(t *testing.T) {
			sendInvalid, sendValid, transport := setup(respondWith(http.StatusOK, "{}"))

			for range 10 {
				sendInvalid(t)
			}

			assert.NoError(t, sendValid(t))
			assert.EqualValues(t, 1, transport.calls.Load())
		})

		t.Run("Should not reset the count of real failures with "+name, func(t *testing.T) {
			sendInvalid, sendValid, transport := setup(respondWith(http.StatusServiceUnavailable, ""))

			for range 4 {
				assert.Error(t, sendValid(t))
			}
			sendInvalid(t)
			assert.Error(t, sendValid(t))

			assert.EqualError(t, sendValid(t), errServiceNotAvailable)
			assert.EqualValues(t, 5, transport.calls.Load())
		})

		t.Run("Should not change a half-open circuit breaker with "+name, func(t *testing.T) {
			sendInvalid, sendValid, transport := setup(respondWith(http.StatusServiceUnavailable, ""))

			synctest.Test(t, func(t *testing.T) {
				for range 5 {
					assert.Error(t, sendValid(t))
				}
				time.Sleep(11 * time.Second)

				// as failures they would open it again; as successes, close it
				for range 5 {
					sendInvalid(t)
				}

				assert.NotEqual(t, errServiceNotAvailable, sendValid(t).Error())
				assert.EqualError(t, sendValid(t), errServiceNotAvailable)
				assert.EqualValues(t, 6, transport.calls.Load())
			})
		})
	}
}
