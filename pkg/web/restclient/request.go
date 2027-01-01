package restclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/logging"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring"
	colibrimonitoringbase "github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring/colibri-monitoring-base"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/database/cacheDB"
)

const (
	requestCtxIsEmpty    string = "context is empty"
	requestClientIsEmpty string = "client is empty"
	requestMethodIsEmpty string = "http method is empty"
	requestCacheIsEmpty  string = "cache is empty"
	retriesWarnMsg       string = "[%dx] call to the url '%s'. status code = %d | general error: %v | response error: %v"
)

var (
	// retryableMethods are the read-only methods, the only ones safe to repeat without
	// knowing whether the server processed the failed attempt.
	retryableMethods = []string{http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace}

	// retryableStatusCodes are the responses that a later attempt may turn into a success.
	retryableStatusCodes = []int{
		http.StatusRequestTimeout,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	}
)

// Request struct for http requests
type Request[T ResponseSuccessData, E ResponseErrorData] struct {
	Ctx        context.Context
	Client     *RestClient
	HttpMethod string // use http.methodXXX

	Cache           *cacheDB.Cache[T]
	Path            string
	Headers         map[string]string
	Body            any
	MultipartFields map[string]any
	writer          *multipart.Writer
}

// Call executes the HTTP request and handles retries and caching.
//
// It validates the request, checks cache, executes the request with retries, handles success, and logs errors.
// Returns the response data.
func (rc Request[T, E]) Call() (response ResponseData[T, E]) {
	var tx any
	tx, rc.Ctx = monitoring.StartTransaction(rc.Ctx, "HTTP Client", colibrimonitoringbase.SpanKindInternal)
	defer monitoring.EndTransaction(tx)

	if err := rc.validate(); err != nil {
		return newResponseData[T, E](http.StatusInternalServerError, nil, nil, nil, err)
	}

	// an error only means that the entry cannot be identified: the request goes without cache
	cache, _ := rc.entryCache()
	if cache != nil {
		data, statusCode, _ := cache.OneWithStatus(contextWithSentIDs(rc.Ctx, rc.Headers))
		if data != nil {
			return &responseData[T, E]{statusCode: statusCode, successBody: data, fromCache: true}
		}
	}

	maxRetries := rc.maxRetries()
	for execution := range maxRetries + 1 {
		var retryable bool
		response, retryable = rc.execute()
		if response.HasSuccess() {
			if cache != nil {
				cache.SetWithStatus(contextWithSentIDs(rc.Ctx, rc.Headers), response.SuccessBody(), response.StatusCode())
			}
			break
		}

		if maxRetries > 0 {
			logging.
				Warn(rc.Ctx).
				Msgf(retriesWarnMsg, execution+1, rc.getUrl(), response.StatusCode(), response.Error(), response.ErrorBody())
		}

		if !retryable || execution == maxRetries || !rc.waitToRetry() {
			break
		}
	}

	return
}

// DelCache removes the response of this request from its cache.
//
// The request must be equal to the one of Call: with a cache created with PerRequest, the entry is
// found by the method, URL and body, and with PerTenant or PerUser, by the tenant or user too.
// Returns an error if there is no cache or if the entry cannot be identified, which is always the
// case of a multipart request with PerRequest.
func (rc Request[T, E]) DelCache() error {
	if err := rc.validate(); err != nil {
		return err
	}

	if !rc.hasCache() {
		return errors.New(requestCacheIsEmpty)
	}

	cache, err := rc.entryCache()
	if err != nil {
		return err
	}

	return cache.Del(contextWithSentIDs(rc.Ctx, rc.Headers))
}

// entryCache returns the cache for the entry of this request, or nil if it has no cache.
//
// Returns an error if the cache is per request and the request cannot be identified: the body is
// invalid, or it is multipart, whose files would be consumed before being sent.
func (rc *Request[T, E]) entryCache() (*cacheDB.Cache[T], error) {
	if !rc.hasCache() || !rc.Cache.IsPerRequest() {
		return rc.Cache, nil
	}

	if len(rc.MultipartFields) > 0 {
		return nil, cacheDB.ErrRequestRequired
	}

	var body []byte
	reader, err := rc.getBytesBody()
	if err != nil {
		return nil, err
	}
	if reader != nil {
		if body, err = io.ReadAll(reader); err != nil {
			return nil, err
		}
	}

	return rc.Cache.WithRequest(rc.HttpMethod, rc.getUrl(), string(body)), nil
}

// validate checks if the Request struct fields are valid and returns an error if any are missing.
//
// No parameters.
// Returns an error.
func (rc *Request[T, E]) validate() error {
	if rc.Ctx == nil {
		return errors.New(requestCtxIsEmpty)
	}

	if rc.Client == nil {
		return errors.New(requestClientIsEmpty)
	}

	if rc.HttpMethod == "" {
		return errors.New(requestMethodIsEmpty)
	}

	return nil
}

// hasCache checks if the Request struct has a cache attached.
//
// No parameters.
// Returns a boolean.
func (rc *Request[T, E]) hasCache() bool {
	return rc.Cache != nil
}

// getUrl returns the full URL by combining the base URL with the path.
//
// No parameters.
// Returns a string.
func (rc *Request[T, E]) getUrl() string {
	return fmt.Sprintf("%s%s", rc.Client.baseURL, rc.Path)
}

// getSleepDuration returns the sleep duration as a time.Duration.
//
// No parameters.
// Returns a time.Duration.
func (rc *Request[T, E]) getSleepDuration() time.Duration {
	return time.Duration(rc.Client.retrySleep) * time.Second
}

// maxRetries returns how many times the request may be repeated after the first attempt.
//
// It is zero for methods that are not read-only and for multipart requests, whose files are
// consumed by the first attempt.
// Returns an int.
func (rc *Request[T, E]) maxRetries() int {
	if len(rc.MultipartFields) > 0 || !slices.Contains(retryableMethods, rc.HttpMethod) {
		return 0
	}

	return int(rc.Client.retries)
}

// waitToRetry waits the sleep duration before the next attempt.
//
// No parameters.
// Returns false if the request context ended, in which case there must be no other attempt.
func (rc *Request[T, E]) waitToRetry() bool {
	timer := time.NewTimer(rc.getSleepDuration())
	defer timer.Stop()

	select {
	case <-rc.Ctx.Done():
	case <-timer.C:
	}

	return rc.Ctx.Err() == nil
}

// getBytesBody returns the body as an io.Reader and an error.
//
// No parameters.
// Returns an io.Reader and an error.
func (rc *Request[T, E]) getBytesBody() (io.Reader, error) {
	if rc.Body == nil && len(rc.MultipartFields) == 0 {
		return nil, nil
	}

	if len(rc.MultipartFields) > 0 {
		return rc.processMultipartFields()
	}

	if reflect.ValueOf(rc.Body).Kind() == reflect.String {
		return strings.NewReader(fmt.Sprintf("%v", rc.Body)), nil
	}

	requestBody, err := json.Marshal(rc.Body)
	if err != nil {
		return nil, fmt.Errorf("could not marshal body: %w", err)
	}

	return bytes.NewBuffer(requestBody), nil
}

// processMultipartFields processes the multipart fields and returns the io.Reader and an error.
//
// No parameters.
// Returns an io.Reader and an error.
func (rc *Request[T, E]) processMultipartFields() (io.Reader, error) {
	body := &bytes.Buffer{}
	rc.writer = multipart.NewWriter(body)
	for fieldName, contentField := range rc.MultipartFields {
		if err := rc.processField(fieldName, contentField); err != nil {
			return nil, err
		}
	}

	if err := rc.writer.Close(); err != nil {
		return nil, err
	}

	return body, nil
}

// processField processes the field based on its type and performs the necessary actions accordingly.
//
// fieldName: the name of the field being processed (string).
// contentField: the content of the field being processed (any).
// Returns an error if any issues occur during processing.
func (rc *Request[T, E]) processField(fieldName string, contentField any) error {
	if file, ok := contentField.(MultipartFile); ok {
		part, err := rc.createFilePart(fieldName, file)
		if err != nil {
			return err
		}

		if _, err := io.Copy(part, file.File); err != nil {
			return err
		}
	} else if str, ok := contentField.(string); ok {
		if err := rc.writer.WriteField(fieldName, str); err != nil {
			return err
		}
	} else {
		return errors.New("error while sending the multipart/form-data: data type not allowed")
	}

	return nil
}

// createFilePart creates a file part for the request based on the field name and the file.
//
// fieldName: the name of the field for the file part (string).
// file: the file to be processed (MultipartFile).
// Returns an io.Writer and an error.
func (rc *Request[T, E]) createFilePart(fieldName string, file MultipartFile) (io.Writer, error) {
	if file.ContentType != "" {
		return rc.createCustomContentTypeFormFile(fieldName, file)
	}

	return rc.writer.CreateFormFile(fieldName, file.FileName)
}

// createCustomContentTypeFormFile creates a custom content type form file for the request.
//
// fieldName: the name of the field for the file part (string).
// file: the file to be processed (MultipartFile).
// Returns an io.Writer and an error.
func (rc *Request[T, E]) createCustomContentTypeFormFile(fieldName string, file MultipartFile) (io.Writer, error) {
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, file.FileName))
	h.Set("Content-Type", file.ContentType)

	return rc.writer.CreatePart(h)
}

// addHeadersInRequest sets the headers in the HTTP request based on the headers map in the Request struct.
//
// req: the HTTP request to add headers to (*http.Request).
// Return type: void
func (rc *Request[T, E]) addHeadersInRequest(req *http.Request) {
	for key, value := range rc.Headers {
		req.Header.Set(key, value)
	}
}

// newRequest builds the HTTP request with its body and headers.
//
// No parameters.
// Returns an error if the request is invalid and must not be sent.
func (rc *Request[T, E]) newRequest() (*http.Request, error) {
	bytesBody, err := rc.getBytesBody()
	if err != nil {
		return nil, err
	}

	request, err := http.NewRequestWithContext(rc.Ctx, rc.HttpMethod, rc.getUrl(), bytesBody)
	if err != nil {
		return nil, err
	}

	rc.addHeadersInRequest(request)
	if rc.Client.propagateAuthContext {
		addAuthContextInRequest(request)
	}
	if len(rc.MultipartFields) > 0 {
		request.Header.Add("Content-Type", rc.writer.FormDataContentType())
	}
	if correlationIDParam := rc.Ctx.Value(logging.CorrelationIDParam); correlationIDParam != nil {
		request.Header.Add("X-Correlation-ID", correlationIDParam.(string))
	}

	if err := validateRequest(request); err != nil {
		return nil, err
	}

	return request, nil
}

// execute executes the HTTP request and processes the response data.
//
// No parameters.
// Returns a ResponseData containing the response data and any errors, and whether a failure
// is worth another attempt. The status code alone does not tell, because failures without a
// response are also reported as 500.
func (rc *Request[T, E]) execute() (response ResponseData[T, E], retryable bool) {
	if !rc.Client.cb.Ready() {
		return newResponseData[T, E](http.StatusInternalServerError, nil, nil, nil, errors.New(errServiceNotAvailable)), false
	}

	// built before the circuit breaker is involved: a request that is never sent says nothing
	// about the service, so it counts neither as a failure nor as a success.
	request, err := rc.newRequest()
	if err != nil {
		return newResponseData[T, E](http.StatusInternalServerError, nil, nil, nil, err), false
	}

	defer func() {
		err = rc.Client.cb.Done(rc.Ctx, err)
	}()

	resp, err := rc.Client.client.Do(request)
	if err != nil {
		return newResponseData[T, E](http.StatusInternalServerError, nil, nil, nil, err), rc.Ctx.Err() == nil && !isPermanentError(err)
	}

	defer resp.Body.Close()
	body := &readErrorRecorder{ReadCloser: resp.Body}
	resp.Body = body
	if !statusCodeIsOK(resp) {
		errBody, respErr := processErrorResponse[E](resp)
		// err is what the circuit breaker sees. Only a 5xx is a failure of the service: with a
		// 4xx it is answering, and a few not found in a row must not block it.
		if resp.StatusCode >= http.StatusInternalServerError {
			err = respErr
		}

		return newResponseData[T, E](resp.StatusCode, resp.Header, nil, errBody, respErr), slices.Contains(retryableStatusCodes, resp.StatusCode)
	}

	decodedResponse, err := decodeResponse[T](resp)
	return newResponseData[T, E](resp.StatusCode, resp.Header, decodedResponse, nil, err), body.err != nil && rc.Ctx.Err() == nil
}

// readErrorRecorder keeps the error that interrupted the reading of a response body. It tells
// a transport error from an invalid body, because the JSON decoder reports both a dropped
// connection and a truncated document as io.ErrUnexpectedEOF.
type readErrorRecorder struct {
	io.ReadCloser
	err error
}

// Read reads from the body and records any error other than io.EOF.
func (r *readErrorRecorder) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		r.err = err
	}

	return n, err
}

func statusCodeIsOK(resp *http.Response) bool {
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// processErrorResponse decodes the response error data and handles different error scenarios.
//
// Takes an http.Response as input.
// Returns a pointer to the response error data and an error.
func processErrorResponse[E ResponseErrorData](resp *http.Response) (*E, error) {
	respErr, derr := decodeResponse[E](resp)
	if respErr != nil {
		return respErr, fmt.Errorf("error body decoded with %d status code", resp.StatusCode)
	} else if derr != nil {
		return nil, fmt.Errorf("%d status code. body decoder error: %w", resp.StatusCode, derr)
	}

	return nil, fmt.Errorf(errResponseWithEmptyBody, resp.StatusCode)
}

// decodeResponse decodes the response body from an http response into a generic type T.
//
// resp: the http response object to decode
// Returns a pointer to the decoded response model of type T and an error
func decodeResponse[T any](resp *http.Response) (*T, error) {
	if resp.ContentLength == 0 {
		return nil, nil
	}

	var responseModel T
	err := json.NewDecoder(resp.Body).Decode(&responseModel)
	switch {
	case err == io.EOF:
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("could not decode response: %w", err)
	}

	return &responseModel, nil
}
