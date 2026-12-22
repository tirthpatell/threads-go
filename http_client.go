package threads

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// HTTPClient wraps the standard HTTP client with additional functionality.
//
// rateLimiter is stored in an atomic.Pointer so Client.DisableRateLimiting
// and Client.EnableRateLimiting can swap it safely under a concurrent
// request path without tearing. Readers must go through getRateLimiter().
type HTTPClient struct {
	mu                   sync.RWMutex
	client               *http.Client
	logger               Logger
	retryConfig          *RetryConfig
	rateLimiter          atomic.Pointer[RateLimiter]
	baseURL              string
	userAgent            string
	maxResponseBodySize  int64
	allowInsecureBaseURL bool
}

// RequestOptions holds options for HTTP requests
type RequestOptions struct {
	Method      string
	Path        string
	QueryParams url.Values
	Body        interface{}
	Headers     map[string]string
	Context     context.Context

	// notIdempotent marks a request that would act twice if it were sent twice.
	// It is retried only when the API refused it for exceeding a rate limit.
	notIdempotent bool
}

// Response wraps HTTP response with additional metadata
type Response struct {
	*http.Response
	Body       []byte
	RequestID  string
	RateLimit  *RateLimitInfo
	Duration   time.Duration
	StatusCode int
}

// RateLimitInfo contains rate limiting information from response headers
type RateLimitInfo struct {
	Limit      int           `json:"limit"`
	Remaining  int           `json:"remaining"`
	Reset      time.Time     `json:"reset"`
	RetryAfter time.Duration `json:"retry_after,omitempty"`
}

// NewHTTPClient creates a new HTTP client with the provided configuration
func NewHTTPClient(config *Config, rateLimiter *RateLimiter) *HTTPClient {
	h := &HTTPClient{}
	h.updateConfig(config)
	h.rateLimiter.Store(rateLimiter)
	return h
}

func defaultRetryConfig() RetryConfig {
	return RetryConfig{
		MaxRetries:    3,
		InitialDelay:  time.Second,
		MaxDelay:      30 * time.Second,
		BackoffFactor: 2,
	}
}

// effectiveRetryConfig returns a private copy of config, or the defaults when
// config is nil. Copying matters because the caller keeps ownership of the
// *RetryConfig it passed to NewClient and may write to it concurrently.
func effectiveRetryConfig(config *RetryConfig) *RetryConfig {
	retryConfig := defaultRetryConfig()
	if config != nil {
		retryConfig = *config
	}
	return &retryConfig
}

// updateConfig atomically applies configuration used by future requests.
// Requests already in flight continue with their original snapshot.
func (h *HTTPClient) updateConfig(config *Config) {
	timeout := DefaultHTTPTimeout
	baseURL := BaseAPIURL
	userAgent := DefaultUserAgent
	maxResponseBodySize := int64(DefaultMaxResponseBodySize)
	allowInsecureBaseURL := false
	var logger Logger
	var retryConfig *RetryConfig
	var customClient *http.Client

	if config != nil {
		customClient = config.HTTPClient
		if config.HTTPTimeout > 0 {
			timeout = config.HTTPTimeout
		}
		if config.BaseURL != "" {
			baseURL = config.BaseURL
		}
		if config.UserAgent != "" {
			userAgent = config.UserAgent
		}
		if config.MaxResponseBodySize > 0 {
			maxResponseBodySize = config.MaxResponseBodySize
		}
		logger = config.Logger
		allowInsecureBaseURL = config.AllowInsecureBaseURL
		retryConfig = effectiveRetryConfig(config.RetryConfig)
	} else {
		retryConfig = effectiveRetryConfig(nil)
	}

	h.mu.Lock()
	if customClient != nil {
		h.client = customClient
	} else {
		h.client = &http.Client{Timeout: timeout}
	}
	h.logger = logger
	h.retryConfig = retryConfig
	h.baseURL = strings.TrimRight(baseURL, "/")
	h.userAgent = userAgent
	h.maxResponseBodySize = maxResponseBodySize
	h.allowInsecureBaseURL = allowInsecureBaseURL
	h.mu.Unlock()
}

type httpConfigSnapshot struct {
	client               *http.Client
	logger               Logger
	retryConfig          RetryConfig
	baseURL              string
	userAgent            string
	maxResponseBodySize  int64
	allowInsecureBaseURL bool
}

// withoutRetries returns a copy that sends each request once.
func (s httpConfigSnapshot) withoutRetries() httpConfigSnapshot {
	s.retryConfig.MaxRetries = 0
	return s
}

func (h *HTTPClient) configSnapshot() httpConfigSnapshot {
	h.mu.RLock()
	snapshot := httpConfigSnapshot{
		client:               h.client,
		logger:               h.logger,
		baseURL:              h.baseURL,
		userAgent:            h.userAgent,
		maxResponseBodySize:  h.maxResponseBodySize,
		allowInsecureBaseURL: h.allowInsecureBaseURL,
		retryConfig:          defaultRetryConfig(),
	}
	if h.retryConfig != nil {
		snapshot.retryConfig = *h.retryConfig
	}
	h.mu.RUnlock()

	if snapshot.client == nil {
		snapshot.client = &http.Client{Timeout: DefaultHTTPTimeout}
	}
	if snapshot.baseURL == "" {
		snapshot.baseURL = BaseAPIURL
	}
	if snapshot.userAgent == "" {
		snapshot.userAgent = DefaultUserAgent
	}
	if snapshot.maxResponseBodySize <= 0 {
		snapshot.maxResponseBodySize = DefaultMaxResponseBodySize
	}
	return snapshot
}

func (h *HTTPClient) getRateLimiter() *RateLimiter {
	return h.rateLimiter.Load()
}

func (h *HTTPClient) setRateLimiter(rl *RateLimiter) {
	h.rateLimiter.Store(rl)
}

// Do executes an HTTP request with retry logic and error handling, using the
// transport configuration current at the time of the call.
func (h *HTTPClient) Do(opts *RequestOptions, accessToken string) (*Response, error) {
	return h.DoWithConfig(opts, accessToken, h.configSnapshot())
}

// DoWithConfig is Do against an explicit transport snapshot. Callers that read
// credentials out of the client configuration must pass the snapshot captured
// alongside that configuration, so a concurrent UpdateConfig cannot pair old
// credentials with a new destination.
func (h *HTTPClient) DoWithConfig(opts *RequestOptions, accessToken string, requestConfig httpConfigSnapshot) (*Response, error) {
	if opts.Context == nil {
		opts.Context = context.Background()
	}

	// Only wait for rate limiter if we've been explicitly rate limited by the API
	if rl := h.getRateLimiter(); rl != nil && rl.ShouldWait() {
		if err := rl.Wait(opts.Context); err != nil {
			return nil, fmt.Errorf("rate limiter wait failed: %w", err)
		}
	}

	var lastErr error
	maxRetries := requestConfig.retryConfig.MaxRetries
	delay := requestConfig.retryConfig.InitialDelay

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			wait := delay
			if retryAfter := retryAfterOf(lastErr); retryAfter > wait {
				wait = retryAfter
			}
			if err := sleepCtx(opts.Context, wait); err != nil {
				return nil, err
			}

			// Exponential backoff
			delay = time.Duration(float64(delay) * requestConfig.retryConfig.BackoffFactor)
			if delay > requestConfig.retryConfig.MaxDelay {
				delay = requestConfig.retryConfig.MaxDelay
			}
		}

		resp, err := h.executeRequest(opts, accessToken, requestConfig)
		if err != nil {
			lastErr = err

			if opts.notIdempotent && !IsRateLimitError(err) {
				return nil, notTemporary(err)
			}

			// Check if error is retry-able
			if !h.isRetryableError(err) {
				return nil, err
			}

			// A retry before the API's own deadline is refused again. Report the
			// rate limit now if waiting that long is not possible.
			if retryAfter := retryAfterOf(err); retryAfter > 0 {
				deadline, hasDeadline := opts.Context.Deadline()
				if retryAfter > requestConfig.retryConfig.MaxDelay || (hasDeadline && time.Until(deadline) < retryAfter) {
					return nil, err
				}
			}

			h.logRetry(requestConfig.logger, attempt, maxRetries, err)
			continue
		}

		// Update rate limiter with response headers
		if rl := h.getRateLimiter(); rl != nil && resp.RateLimit != nil {
			rl.UpdateFromHeaders(resp.RateLimit)
		}

		return resp, nil
	}

	return nil, fmt.Errorf("request failed after %d retries: %w", maxRetries, lastErr)
}

// notTemporary clears the flags that tell a caller to retry, from the error of a
// request that may have taken effect.
func notTemporary(err error) error {
	if base := extractBaseError(err); base != nil {
		base.IsTransient = false
	}
	var netErr *NetworkError
	if errors.As(err, &netErr) {
		netErr.Temporary = false
	}
	return err
}

// retryAfterOf returns how long the API asked to wait before retrying, or 0.
func retryAfterOf(err error) time.Duration {
	var rateLimitErr *RateLimitError
	if errors.As(err, &rateLimitErr) {
		return rateLimitErr.RetryAfter
	}
	return 0
}

// executeRequest performs a single HTTP request
func (h *HTTPClient) executeRequest(opts *RequestOptions, accessToken string, requestConfig httpConfigSnapshot) (*Response, error) {
	startTime := time.Now()

	if err := validateBaseURL(requestConfig.baseURL, requestConfig.allowInsecureBaseURL); err != nil {
		return nil, fmt.Errorf("invalid BaseURL: %w", err)
	}

	// Build URL
	fullURL, err := buildRequestURL(requestConfig.baseURL, opts.Path, opts.QueryParams)
	if err != nil {
		return nil, err
	}

	// Prepare request body
	var bodyReader io.Reader
	var contentType string

	if opts.Body != nil {
		switch body := opts.Body.(type) {
		case string:
			bodyReader = strings.NewReader(body)
			contentType = "text/plain"
		case []byte:
			bodyReader = bytes.NewReader(body)
			contentType = "application/octet-stream"
		case url.Values:
			bodyReader = strings.NewReader(body.Encode())
			contentType = "application/x-www-form-urlencoded"
		default:
			// JSON encode by default
			jsonData, err := json.Marshal(body)
			if err != nil {
				return nil, fmt.Errorf("failed to marshal request body: %w", err)
			}
			bodyReader = bytes.NewReader(jsonData)
			contentType = "application/json"
		}
	}

	// Create HTTP request
	req, err := http.NewRequestWithContext(opts.Context, opts.Method, fullURL, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	// Set headers
	req.Header.Set("User-Agent", requestConfig.userAgent)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}

	// Add custom headers
	for key, value := range opts.Headers {
		req.Header.Set(key, value)
	}

	// Log request
	h.logRequest(requestConfig.logger, req, opts.Body)

	// Execute request
	httpResp, err := requestConfig.client.Do(req)
	if err != nil {
		return nil, h.wrapNetworkError(opts.Context, err)
	}
	defer func(Body io.ReadCloser) {
		err := Body.Close()
		if err != nil && requestConfig.logger != nil {
			requestConfig.logger.Error("Failed to close response body", "error", err)
		}
	}(httpResp.Body)

	// Read at most the configured limit plus one byte so oversized responses
	// are rejected without allowing an untrusted server to exhaust memory.
	readLimit := requestConfig.maxResponseBodySize
	if readLimit < math.MaxInt64 {
		readLimit++
	}
	respBody, err := io.ReadAll(io.LimitReader(httpResp.Body, readLimit))
	if err != nil {
		// The server already received the request and may have acted on it,
		// so a failed body read is never temporary and never retried.
		err = sanitizeNetworkError(err)
		return nil, NewNetworkErrorWithCause(0, "Network error", err.Error(), false, err)
	}
	if int64(len(respBody)) > requestConfig.maxResponseBodySize {
		return nil, fmt.Errorf("%w: limit is %d bytes", ErrResponseTooLarge, requestConfig.maxResponseBodySize)
	}

	// Create response wrapper
	resp := &Response{
		Response:   httpResp,
		Body:       respBody,
		RequestID:  httpResp.Header.Get("X-Fb-Request-Id"),
		StatusCode: httpResp.StatusCode,
		Duration:   time.Since(startTime),
		RateLimit:  h.parseRateLimitHeaders(httpResp.Header),
	}

	// Log response
	h.logResponse(requestConfig.logger, resp)

	// Check for HTTP errors
	if httpResp.StatusCode >= 400 {
		return resp, h.createErrorFromResponse(resp)
	}

	return resp, nil
}

func buildRequestURL(baseURL, path string, queryParams url.Values) (string, error) {
	if path == "" || !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("request path must start with /")
	}

	pathURL, err := url.Parse(path)
	if err != nil || pathURL.IsAbs() || pathURL.Host != "" || pathURL.RawQuery != "" || pathURL.ForceQuery || pathURL.Fragment != "" {
		return "", fmt.Errorf("request path must not contain an origin, query, or fragment")
	}

	requestURL, err := url.Parse(strings.TrimRight(baseURL, "/") + pathURL.EscapedPath())
	if err != nil {
		return "", fmt.Errorf("failed to build request URL: %w", err)
	}
	requestURL.RawQuery = queryParams.Encode()
	return requestURL.String(), nil
}

// parseRateLimitHeaders extracts rate limit information from response headers
func (h *HTTPClient) parseRateLimitHeaders(headers http.Header) *RateLimitInfo {
	rateLimitInfo := &RateLimitInfo{}

	if limitStr := headers.Get("X-RateLimit-Limit"); limitStr != "" {
		if limit, err := strconv.Atoi(limitStr); err == nil {
			rateLimitInfo.Limit = limit
		}
	}

	if remainingStr := headers.Get("X-RateLimit-Remaining"); remainingStr != "" {
		if remaining, err := strconv.Atoi(remainingStr); err == nil {
			rateLimitInfo.Remaining = remaining
		}
	}

	if resetStr := headers.Get("X-RateLimit-Reset"); resetStr != "" {
		if resetTime, err := strconv.ParseInt(resetStr, 10, 64); err == nil {
			rateLimitInfo.Reset = time.Unix(resetTime, 0)
		}
	}

	if retryAfterStr := headers.Get("Retry-After"); retryAfterStr != "" {
		rateLimitInfo.RetryAfter = parseRetryAfter(retryAfterStr)
	}

	// Return nil if no rate limit headers found
	if rateLimitInfo.Limit == 0 && rateLimitInfo.Remaining == 0 && rateLimitInfo.Reset.IsZero() {
		return nil
	}

	return rateLimitInfo
}

// parseRetryAfter reads a Retry-After header, which holds seconds or a date.
func parseRetryAfter(value string) time.Duration {
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		if wait := time.Until(at); wait > 0 {
			return wait
		}
	}
	return 0
}

// createErrorFromResponse creates appropriate error types based on HTTP response
func (h *HTTPClient) createErrorFromResponse(resp *Response) error {
	var apiErr struct {
		Error struct {
			Message        string `json:"message"`
			Type           string `json:"type"`
			Code           int    `json:"code"`
			IsTransient    bool   `json:"is_transient"`
			ErrorSubcode   int    `json:"error_subcode"`
			ErrorUserTitle string `json:"error_user_title"`
			ErrorUserMsg   string `json:"error_user_msg"`
		} `json:"error"`
		// The OAuth endpoints answer {"error_type", "code", "error_message"}
		ErrorMessage string `json:"error_message"`
	}

	// Try to parse error response
	message := fmt.Sprintf("HTTP %d", resp.StatusCode)
	errorCode := resp.StatusCode
	isTransient := false

	if len(resp.Body) > 0 {
		if err := json.Unmarshal(resp.Body, &apiErr); err == nil {
			if apiErr.Error.Message != "" {
				message = apiErr.Error.Message
				isTransient = apiErr.Error.IsTransient
				if apiErr.Error.Code != 0 {
					errorCode = apiErr.Error.Code
				}
			} else if apiErr.ErrorMessage != "" {
				message = apiErr.ErrorMessage
			}
		}
	}

	details := truncateDetails(resp.Body)

	// API-level auth codes take priority over HTTP status. Meta returns 5xx
	// for token failures on some endpoints (e.g. /debug_token returns HTTP 500
	// for error 190), which would otherwise be misclassified as retryable 5xx.
	var resultErr error
	switch status := resp.StatusCode; {
	case isAuthErrorCode(errorCode):
		isTransient = false
		resultErr = NewAuthenticationError(errorCode, message, details)
	case status == 429 || isRateLimitErrorCode(errorCode):
		retryAfter := time.Duration(0)
		resetTime := time.Time{}
		if resp.RateLimit != nil {
			if resp.RateLimit.RetryAfter > 0 {
				retryAfter = resp.RateLimit.RetryAfter
			}
			if !resp.RateLimit.Reset.IsZero() {
				resetTime = resp.RateLimit.Reset
				if wait := time.Until(resetTime); retryAfter == 0 && wait > 0 {
					retryAfter = wait
				}
			}
		}

		// Mark the rate limiter as rate limited by the API
		if rl := h.getRateLimiter(); rl != nil {
			if resetTime.IsZero() {
				// If no reset time provided, estimate based on retry after
				resetTime = time.Now().Add(retryAfter)
			}
			rl.MarkRateLimited(resetTime)
		}

		// A Retry-After without a limit is about this request. It must not make
		// the shared limiter hold back every other one.
		if retryAfter == 0 && resp.Response != nil {
			retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
		}

		resultErr = NewRateLimitError(errorCode, message, details, retryAfter)
	case status == 401 || status == 403:
		resultErr = NewAuthenticationError(errorCode, message, details)
	case status == 400 || status == 422:
		resultErr = NewValidationError(errorCode, message, details, "")
	default:
		resultErr = NewAPIError(errorCode, message, details, resp.RequestID)
	}

	setErrorMetadata(resultErr, isTransient, resp.StatusCode, apiErr.Error.ErrorSubcode)
	if base := extractBaseError(resultErr); base != nil {
		base.UserTitle = apiErr.Error.ErrorUserTitle
		base.UserMessage = apiErr.Error.ErrorUserMsg
	}

	return resultErr
}

// truncateDetails returns the first 500 bytes of body as valid UTF-8.
func truncateDetails(body []byte) string {
	if len(body) <= 500 {
		return string(body)
	}
	return strings.ToValidUTF8(string(body[:500]), "") + "..."
}

// errCodePermission is Meta's code for a missing permission.
const errCodePermission = 10

// isAuthErrorCode reports whether code is a well-known Meta/Threads top-level
// auth error that should always map to AuthenticationError, regardless of HTTP
// status. Meta returns 5xx for these on some endpoints (e.g. /debug_token).
// Subcodes (463 = token expired, 467 = missing permissions) nest under 190
// and are handled by the caller via setErrorMetadata.
func isAuthErrorCode(code int) bool {
	switch code {
	case 190, // Invalid/revoked/expired access token (subcodes 463, 467)
		102: // Session invalidated / login required
		return true
	}
	return false
}

// isRateLimitErrorCode reports whether code is one of Meta's throttling codes.
// The API sends them with other statuses than 429 too. See
// https://developers.facebook.com/docs/graph-api/overview/rate-limiting
func isRateLimitErrorCode(code int) bool {
	switch code {
	case 4, // App request limit reached
		17,  // User request limit reached
		32,  // User or app limit of the Pages API reached
		613: // Custom rate limit reached
		return true
	}
	return false
}

// isNonRetryablePermanentErrorCode reports whether the given Meta error code
// is a permanent failure that won't be fixed by retrying. Meta returns HTTP
// 5xx for these on some endpoints (notably /threads_publish), which would
// otherwise be misclassified as a transient 5xx and retried — wasting API
// quota that's counted per attempt.
//
// Auth codes (190, 102) are deliberately not listed here; they go through the
// IsAuthenticationError() short-circuit at the top of isRetryableError.
func isNonRetryablePermanentErrorCode(code int) bool {
	switch code {
	case errCodePermission:
		// GraphMethodException — "Application does not have permission for
		// this action". Meta returns this from /threads_publish for some
		// app/permission configurations; per the API troubleshooting docs
		// the publish may actually have succeeded even when this is
		// returned, so callers can recover by checking container status.
		// Retrying the publish never helps and burns publishing quota.
		return true
	}
	return false
}

// wrapNetworkError wraps network errors with appropriate error types.
// The original error is preserved as the Cause, so errors.Is/errors.As
// can inspect it (e.g., to detect context.Canceled).
func (h *HTTPClient) wrapNetworkError(ctx context.Context, err error) error {
	err = sanitizeNetworkError(err)

	if contextDone(ctx) {
		return NewNetworkErrorWithCause(0, "Network error", err.Error(), false, err)
	}

	// Check for timeout errors
	if timeoutErr, ok := err.(interface{ Timeout() bool }); ok && timeoutErr.Timeout() {
		return NewNetworkErrorWithCause(0, "Request timeout", err.Error(), true, err)
	}

	// Check for temporary errors
	if tempErr, ok := err.(interface{ Temporary() bool }); ok && tempErr.Temporary() {
		return NewNetworkErrorWithCause(0, "Temporary network error", err.Error(), true, err)
	}

	// Default to permanent network error
	return NewNetworkErrorWithCause(0, "Network error", err.Error(), false, err)
}

// contextDone reports whether the caller's ctx has ended. A retry with the
// same ctx fails again, so a request error is then never temporary. The error
// alone cannot decide this: the error of an http.Client.Timeout also matches
// context.DeadlineExceeded while ctx is still live.
func contextDone(ctx context.Context) bool {
	return ctx != nil && ctx.Err() != nil
}

// sanitizeNetworkError preserves the error chain while redacting credentials
// from URLs embedded by net/http in *url.Error values.
func sanitizeNetworkError(err error) error {
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		return err
	}

	safeErr := *urlErr
	u, parseErr := url.Parse(urlErr.URL)
	if parseErr != nil {
		safeErr.URL = "[REDACTED]"
	} else {
		safeErr.URL = sanitizeURL(u)
	}
	return &safeErr
}

// isRetryableError determines if an error should trigger a retry
func (h *HTTPClient) isRetryableError(err error) bool {
	return isRetryableError(err)
}

func isRetryableError(err error) bool {
	// Authentication errors are never retryable — the token is invalid and
	// no amount of retrying will fix it. Guard this before the status-code
	// check below: setErrorMetadata stores the HTTP status (e.g. 500 from
	// graph.threads.net) on AuthenticationError's embedded BaseError, so the
	// HTTPStatusCode >= 500 branch would otherwise re-enable retries.
	if IsAuthenticationError(err) {
		return false
	}

	// HTTP 429 is retry-able. A throttling code under another status is a used
	// up quota, which a retry seconds later only adds to.
	var rateLimitErr *RateLimitError
	if errors.As(err, &rateLimitErr) {
		status := rateLimitErr.HTTPStatusCode
		return status == 0 || status == http.StatusTooManyRequests || rateLimitErr.IsTransient
	}

	// Temporary network errors are retry-able
	var netErr *NetworkError
	if errors.As(err, &netErr) {
		return netErr.Temporary || netErr.IsTransient
	}

	// Check base error for transient flag or 5xx HTTP status
	baseErr := extractBaseError(err)
	if baseErr != nil {
		// Permanent error codes short-circuit the 5xx branch below. Meta
		// returns 5xx for some non-transient API codes (e.g. code 10 from
		// /threads_publish); without this check we'd retry and burn quota.
		if isNonRetryablePermanentErrorCode(baseErr.Code) {
			return false
		}
		if baseErr.IsTransient {
			return true
		}
		if baseErr.HTTPStatusCode >= 500 && baseErr.HTTPStatusCode < 600 {
			return true
		}
	}

	return false
}

// logRequest logs the outgoing HTTP request
func (h *HTTPClient) logRequest(logger Logger, req *http.Request, body interface{}) {
	if logger == nil {
		return
	}

	fields := []interface{}{
		"method", req.Method,
		"url", sanitizeURL(req.URL),
		"headers", h.sanitizeHeaders(req.Header),
	}

	if body != nil {
		// Don't log sensitive data
		if req.Header.Get("Content-Type") == "application/json" {
			fields = append(fields, "body_type", "json")
		} else {
			fields = append(fields, "body_type", fmt.Sprintf("%T", body))
		}
	}

	logger.Debug("HTTP request", fields...)
}

// logResponse logs the HTTP response
func (h *HTTPClient) logResponse(logger Logger, resp *Response) {
	if logger == nil {
		return
	}

	fields := []interface{}{
		"status_code", resp.StatusCode,
		"duration_ms", resp.Duration.Milliseconds(),
		"request_id", resp.RequestID,
	}

	if resp.RateLimit != nil {
		fields = append(fields,
			"rate_limit_remaining", resp.RateLimit.Remaining,
			"rate_limit_limit", resp.RateLimit.Limit,
		)
	}

	if resp.StatusCode >= 400 {
		fields = append(fields, "response_body", string(resp.Body))
		logger.Error("HTTP response error", fields...)
	} else {
		logger.Debug("HTTP response", fields...)
	}
}

// logRetry logs retry attempts
func (h *HTTPClient) logRetry(logger Logger, attempt, maxRetries int, err error) {
	if logger == nil {
		return
	}

	logger.Warn("HTTP request retry",
		"attempt", attempt+1,
		"max_retries", maxRetries+1,
		"error", err.Error(),
	)
}

// sanitizeHeaders reduces a header set to its names for logging. Values are
// never emitted: RequestOptions.Headers lets callers attach arbitrary headers,
// and a name-based heuristic cannot know that a custom header does not carry a
// credential. Header names alone are enough to debug a request.
func (h *HTTPClient) sanitizeHeaders(headers http.Header) map[string]string {
	sanitized := make(map[string]string, len(headers))
	for key := range headers {
		sanitized[key] = "[REDACTED]"
	}
	return sanitized
}

// sensitiveQueryParams is the set of query-parameter names that may carry
// bearer tokens or app secrets and must be redacted before logging. The
// Threads API token/refresh/debug endpoints accept these as query params
// (see GetLongLivedToken, RefreshToken, DebugToken, GetAppAccessToken).
var sensitiveQueryParams = map[string]struct{}{
	"access_token":  {},
	"client_secret": {},
	"input_token":   {},
	"code":          {},
	"refresh_token": {},
}

// sanitizeURL returns a version of u safe to write to logs: any query
// parameter in sensitiveQueryParams is replaced with [REDACTED]. The original
// URL is not mutated.
func sanitizeURL(u *url.URL) string {
	if u == nil {
		return ""
	}
	// Drop any userinfo before anything else: it may carry credentials and is
	// never needed to identify a request.
	clone := *u
	clone.User = nil
	u = &clone
	if u.RawQuery == "" {
		return u.String()
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		u.RawQuery = "[REDACTED]"
		return u.String()
	}
	redacted := false
	for name := range q {
		if _, ok := sensitiveQueryParams[strings.ToLower(name)]; ok {
			q.Set(name, "[REDACTED]")
			redacted = true
		}
	}
	if !redacted {
		return u.String()
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// GET performs a GET request. It uses context.Background(). Use GETContext to
// bind the request to a caller's context.
func (h *HTTPClient) GET(path string, queryParams url.Values, accessToken string) (*Response, error) {
	return h.GETContext(context.Background(), path, queryParams, accessToken)
}

// GETContext performs a GET request bound to ctx. A nil ctx means context.Background().
func (h *HTTPClient) GETContext(ctx context.Context, path string, queryParams url.Values, accessToken string) (*Response, error) {
	return h.GETWithConfig(ctx, path, queryParams, accessToken, h.configSnapshot())
}

// GETWithConfig performs a GET request bound to ctx against an explicit transport snapshot.
func (h *HTTPClient) GETWithConfig(ctx context.Context, path string, queryParams url.Values, accessToken string, requestConfig httpConfigSnapshot) (*Response, error) {
	return h.DoWithConfig(&RequestOptions{
		Method:      "GET",
		Path:        path,
		QueryParams: queryParams,
		Context:     ctx,
	}, accessToken, requestConfig)
}

// POST performs a POST request. It uses context.Background(). Use POSTContext to
// bind the request to a caller's context.
func (h *HTTPClient) POST(path string, body interface{}, accessToken string) (*Response, error) {
	return h.POSTContext(context.Background(), path, body, accessToken)
}

// POSTContext performs a POST request bound to ctx. A nil ctx means context.Background().
func (h *HTTPClient) POSTContext(ctx context.Context, path string, body interface{}, accessToken string) (*Response, error) {
	return h.POSTWithConfig(ctx, path, body, accessToken, h.configSnapshot())
}

// POSTWithConfig performs a POST request bound to ctx against an explicit transport snapshot.
func (h *HTTPClient) POSTWithConfig(ctx context.Context, path string, body interface{}, accessToken string, requestConfig httpConfigSnapshot) (*Response, error) {
	return h.DoWithConfig(&RequestOptions{
		Method:  "POST",
		Path:    path,
		Body:    body,
		Context: ctx,
	}, accessToken, requestConfig)
}

// PUT performs a PUT request. It uses context.Background(). Use PUTContext to
// bind the request to a caller's context.
func (h *HTTPClient) PUT(path string, body interface{}, accessToken string) (*Response, error) {
	return h.PUTContext(context.Background(), path, body, accessToken)
}

// PUTContext performs a PUT request bound to ctx. A nil ctx means context.Background().
func (h *HTTPClient) PUTContext(ctx context.Context, path string, body interface{}, accessToken string) (*Response, error) {
	return h.Do(&RequestOptions{
		Method:  "PUT",
		Path:    path,
		Body:    body,
		Context: ctx,
	}, accessToken)
}

// DELETE performs a DELETE request. It uses context.Background(). Use DELETEContext
// to bind the request to a caller's context.
func (h *HTTPClient) DELETE(path string, accessToken string) (*Response, error) {
	return h.DELETEContext(context.Background(), path, accessToken)
}

// DELETEContext performs a DELETE request bound to ctx. A nil ctx means context.Background().
func (h *HTTPClient) DELETEContext(ctx context.Context, path string, accessToken string) (*Response, error) {
	return h.Do(&RequestOptions{
		Method:  "DELETE",
		Path:    path,
		Context: ctx,
	}, accessToken)
}
