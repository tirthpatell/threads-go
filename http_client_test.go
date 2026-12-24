package threads

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPClient_RetryOnServerError(t *testing.T) {
	var attempts int32
	handler := func(w http.ResponseWriter, r *http.Request) {
		count := atomic.AddInt32(&attempts, 1)
		if count < 3 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(500)
			_, _ = w.Write([]byte(`{"error":{"message":"Internal error","type":"OAuthException","code":2,"is_transient":true}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries:    3,
		InitialDelay:  10 * time.Millisecond,
		MaxDelay:      50 * time.Millisecond,
		BackoffFactor: 2.0,
	})

	resp, err := httpClient.Do(&RequestOptions{Method: "GET", Path: "/test"}, "token")
	if err != nil {
		t.Fatalf("expected success after retries, got: %v", err)
	}
	if resp.StatusCode != 200 {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}
	if atomic.LoadInt32(&attempts) != 3 {
		t.Errorf("expected 3 attempts, got %d", atomic.LoadInt32(&attempts))
	}
}

func TestHTTPClient_NoRetryOnValidationError(t *testing.T) {
	var attempts int32
	handler := func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"message":"Bad request","type":"OAuthException","code":100}}`))
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries:    3,
		InitialDelay:  10 * time.Millisecond,
		MaxDelay:      50 * time.Millisecond,
		BackoffFactor: 2.0,
	})

	_, err := httpClient.Do(&RequestOptions{Method: "GET", Path: "/test"}, "token")
	if err == nil {
		t.Fatal("expected error for 400")
	}
	if atomic.LoadInt32(&attempts) != 1 {
		t.Errorf("expected 1 attempt (no retry for 400), got %d", atomic.LoadInt32(&attempts))
	}
}

func TestHTTPClient_ContextCancellation(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
		w.WriteHeader(200)
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries:    0,
		InitialDelay:  time.Second,
		MaxDelay:      time.Second,
		BackoffFactor: 1.0,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	_, err := httpClient.Do(&RequestOptions{Method: "GET", Path: "/slow", Context: ctx}, "token")
	if err == nil {
		t.Fatal("expected error from context cancellation")
	}
}

func TestHTTPClient_ParseRateLimitHeaders(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Limit", "100")
		w.Header().Set("X-RateLimit-Remaining", "42")
		w.Header().Set("X-RateLimit-Reset", "1735689600")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{}`))
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1.0,
	})

	resp, err := httpClient.Do(&RequestOptions{Method: "GET", Path: "/test"}, "token")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.RateLimit == nil {
		t.Fatal("expected rate limit info")
	}
	if resp.RateLimit.Limit != 100 {
		t.Errorf("expected limit 100, got %d", resp.RateLimit.Limit)
	}
	if resp.RateLimit.Remaining != 42 {
		t.Errorf("expected remaining 42, got %d", resp.RateLimit.Remaining)
	}
}

func TestHTTPClient_PUT(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" {
			t.Errorf("expected PUT, got %s", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1.0,
	})

	resp, err := httpClient.PUTContext(context.Background(), "/test", url.Values{"key": {"value"}}, "token")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != 200 {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}
}

func TestHTTPClient_DELETE(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" {
			t.Errorf("expected DELETE, got %s", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1.0,
	})

	resp, err := httpClient.DELETEContext(context.Background(), "/test", "token")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != 200 {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}
}

func TestHTTPClient_POST_URLValues(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("expected application/x-www-form-urlencoded, got %s", r.Header.Get("Content-Type"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{}`))
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1.0,
	})

	_, err := httpClient.POSTContext(context.Background(), "/test", url.Values{"key": {"val"}}, "token")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestHTTPClient_POST_JSONBody(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("expected application/json, got %s", r.Header.Get("Content-Type"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{}`))
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1.0,
	})

	// Passing a struct should be JSON-encoded
	_, err := httpClient.POSTContext(context.Background(), "/test", map[string]string{"key": "value"}, "token")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestHTTPClient_POST_StringBody(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "text/plain" {
			t.Errorf("expected text/plain, got %s", r.Header.Get("Content-Type"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{}`))
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1.0,
	})

	_, err := httpClient.POSTContext(context.Background(), "/test", "hello body", "token")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestHTTPClient_POST_ByteBody(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/octet-stream" {
			t.Errorf("expected application/octet-stream, got %s", r.Header.Get("Content-Type"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{}`))
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1.0,
	})

	_, err := httpClient.POSTContext(context.Background(), "/test", []byte("binary data"), "token")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWrapNetworkError_Timeout(t *testing.T) {
	httpClient := &HTTPClient{
		logger: &noopLogger{},
	}
	// Create a timeout error
	timeoutErr := &net.DNSError{IsTimeout: true}
	wrapped := httpClient.wrapNetworkError(context.Background(), timeoutErr)
	var netErr *NetworkError
	if !errors.As(wrapped, &netErr) {
		t.Fatalf("expected NetworkError, got %T", wrapped)
	}
	if !netErr.Temporary {
		t.Error("expected temporary error for timeout")
	}
}

func TestWrapNetworkError_Generic(t *testing.T) {
	httpClient := &HTTPClient{
		logger: &noopLogger{},
	}
	wrapped := httpClient.wrapNetworkError(context.Background(), errors.New("some network problem"))
	var netErr *NetworkError
	if !errors.As(wrapped, &netErr) {
		t.Fatalf("expected NetworkError, got %T", wrapped)
	}
	if netErr.Temporary {
		t.Error("expected non-temporary error for generic error")
	}
}

func TestWrapNetworkError_RedactsSensitiveQueryValues(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	original := &url.Error{
		Op:  "Get",
		URL: "https://api.example.com/debug_token?input_token=INPUT-SECRET&access_token=ACCESS-SECRET&fields=id",
		Err: errors.New("connection refused"),
	}

	wrapped := httpClient.wrapNetworkError(context.Background(), original)
	for _, secret := range []string{"INPUT-SECRET", "ACCESS-SECRET"} {
		if strings.Contains(wrapped.Error(), secret) {
			t.Fatalf("network error exposed %q: %v", secret, wrapped)
		}
	}

	var networkErr *NetworkError
	if !errors.As(wrapped, &networkErr) {
		t.Fatalf("expected NetworkError, got %T", wrapped)
	}
	var safeURLError *url.Error
	if !errors.As(wrapped, &safeURLError) {
		t.Fatalf("expected wrapped *url.Error, got %T", networkErr.Cause)
	}
	if !strings.Contains(safeURLError.URL, "input_token=%5BREDACTED%5D") ||
		!strings.Contains(safeURLError.URL, "access_token=%5BREDACTED%5D") ||
		!strings.Contains(safeURLError.URL, "fields=id") {
		t.Fatalf("unexpected sanitized URL: %s", safeURLError.URL)
	}
}

func TestHTTPClient_ResponseBodyLimit(t *testing.T) {
	t.Run("allows response at limit", func(t *testing.T) {
		httpClient := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("12345678"))
		}), &RetryConfig{
			MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1,
		})
		httpClient.mu.Lock()
		httpClient.maxResponseBodySize = 8
		httpClient.mu.Unlock()

		resp, err := httpClient.GETContext(context.Background(), "/test", nil, "token")
		if err != nil {
			t.Fatalf("expected response at limit to succeed: %v", err)
		}
		if got := string(resp.Body); got != "12345678" {
			t.Fatalf("unexpected response body %q", got)
		}
	})

	t.Run("rejects response over limit", func(t *testing.T) {
		var requests atomic.Int32
		httpClient := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			_, _ = w.Write([]byte("123456789"))
		}), &RetryConfig{
			MaxRetries: 3, InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, BackoffFactor: 1,
		})
		httpClient.mu.Lock()
		httpClient.maxResponseBodySize = 8
		httpClient.mu.Unlock()

		resp, err := httpClient.GETContext(context.Background(), "/test", nil, "token")
		if resp != nil {
			t.Fatalf("expected no response for oversized body, got %#v", resp)
		}
		if !errors.Is(err, ErrResponseTooLarge) {
			t.Fatalf("expected ErrResponseTooLarge, got %v", err)
		}
		if got := requests.Load(); got != 1 {
			t.Fatalf("oversized response must not be retried; got %d requests", got)
		}
	})
}

func TestBuildRequestURLRejectsURLControlDataInPath(t *testing.T) {
	for _, path := range []string{
		"users/123",
		"//attacker.example/path",
		"/users/123?access_token=attacker",
		"/users/123?",
		"/users/123#fragment",
	} {
		if _, err := buildRequestURL("https://graph.threads.net", path, nil); err == nil {
			t.Errorf("expected unsafe path %q to be rejected", path)
		}
	}

	got, err := buildRequestURL("https://graph.threads.net/", "/users/123", url.Values{"fields": {"id"}})
	if err != nil {
		t.Fatalf("expected legitimate path to succeed: %v", err)
	}
	if got != "https://graph.threads.net/users/123?fields=id" {
		t.Fatalf("unexpected request URL %q", got)
	}
}

func TestHTTPClientRejectsCleartextRemoteBaseURLAtRequestBoundary(t *testing.T) {
	httpClient := NewHTTPClient(&Config{
		HTTPTimeout: time.Second,
		RetryConfig: &RetryConfig{
			MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1,
		},
		BaseURL: "http://api.example.com",
	}, nil)

	if _, err := httpClient.GETContext(context.Background(), "/test", nil, "sensitive-token"); err == nil || !strings.Contains(err.Error(), "must use HTTPS") {
		t.Fatalf("expected request boundary to reject remote cleartext BaseURL, got %v", err)
	}
}

func TestCreateErrorFromResponse_401(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	resp := &Response{
		StatusCode: 401,
		Body:       []byte(`{"error":{"message":"Unauthorized","type":"OAuthException","code":190}}`),
	}
	err := httpClient.createErrorFromResponse(resp)
	if !IsAuthenticationError(err) {
		t.Errorf("expected AuthenticationError, got %T", err)
	}
}

func TestCreateErrorFromResponse_429(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	resp := &Response{
		StatusCode: 429,
		Body:       []byte(`{"error":{"message":"rate limited","type":"rate_limit","code":429}}`),
		RateLimit:  &RateLimitInfo{RetryAfter: 60 * time.Second, Reset: time.Now().Add(time.Minute)},
	}
	err := httpClient.createErrorFromResponse(resp)
	if !IsRateLimitError(err) {
		t.Errorf("expected RateLimitError, got %T", err)
	}
}

func TestCreateErrorFromResponse_429_NoRateLimit(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	resp := &Response{
		StatusCode: 429,
		Body:       []byte(`{"error":{"message":"rate limited"}}`),
	}
	err := httpClient.createErrorFromResponse(resp)
	if !IsRateLimitError(err) {
		t.Errorf("expected RateLimitError, got %T", err)
	}
}

func TestCreateErrorFromResponse_429_WithRateLimiter(t *testing.T) {
	rl := NewRateLimiter(&RateLimiterConfig{InitialLimit: 100})
	httpClient := &HTTPClient{logger: &noopLogger{}}
	httpClient.setRateLimiter(rl)
	resp := &Response{
		StatusCode: 429,
		Body:       []byte(`{"error":{"message":"rate limited"}}`),
		RateLimit:  &RateLimitInfo{RetryAfter: 30 * time.Second},
	}
	_ = httpClient.createErrorFromResponse(resp)
	if !rl.IsRateLimited() {
		t.Error("expected rate limiter to be marked as rate limited")
	}
}

func TestCreateErrorFromResponse_400(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	resp := &Response{
		StatusCode: 400,
		Body:       []byte(`{"error":{"message":"Bad request","type":"validation","code":100}}`),
	}
	err := httpClient.createErrorFromResponse(resp)
	if !IsValidationError(err) {
		t.Errorf("expected ValidationError, got %T", err)
	}
}

func TestCreateErrorFromResponse_422(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	resp := &Response{
		StatusCode: 422,
		Body:       []byte(`{"error":{"message":"Unprocessable","type":"validation","code":100}}`),
	}
	err := httpClient.createErrorFromResponse(resp)
	if !IsValidationError(err) {
		t.Errorf("expected ValidationError, got %T", err)
	}
}

func TestCreateErrorFromResponse_500(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	resp := &Response{
		StatusCode: 500,
		Body:       []byte(`{"error":{"message":"Server error","type":"server","code":500,"is_transient":true}}`),
	}
	err := httpClient.createErrorFromResponse(resp)
	if !IsAPIError(err) {
		t.Errorf("expected APIError, got %T", err)
	}
}

func TestCreateErrorFromResponse_EmptyBody(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	resp := &Response{
		StatusCode: 500,
		Body:       nil,
	}
	err := httpClient.createErrorFromResponse(resp)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestCreateErrorFromResponse_LongBody(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	// Create a body longer than 500 chars
	longBody := make([]byte, 600)
	for i := range longBody {
		longBody[i] = 'x'
	}
	resp := &Response{
		StatusCode: 500,
		Body:       longBody,
	}
	err := httpClient.createErrorFromResponse(resp)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestLogRequest_WithLogger(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	req, _ := http.NewRequest("GET", "http://example.com/test", nil)
	// Should not panic
	httpClient.logRequest(httpClient.logger, req, nil)
}

func TestLogRequest_WithJSONBody(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	req, _ := http.NewRequest("POST", "http://example.com/test", nil)
	req.Header.Set("Content-Type", "application/json")
	httpClient.logRequest(httpClient.logger, req, map[string]string{"key": "value"})
}

func TestLogRequest_WithNonJSONBody(t *testing.T) {
	httpClient := &HTTPClient{logger: &noopLogger{}}
	req, _ := http.NewRequest("POST", "http://example.com/test", nil)
	req.Header.Set("Content-Type", "text/plain")
	httpClient.logRequest(httpClient.logger, req, "hello")
}

func TestLogRequest_NilLogger(t *testing.T) {
	httpClient := &HTTPClient{logger: nil}
	req, _ := http.NewRequest("GET", "http://example.com/test", nil)
	// Should not panic
	httpClient.logRequest(httpClient.logger, req, nil)
}

func TestHTTPClient_ParseRetryAfterHeader(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Limit", "100")
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("Retry-After", "60")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{}`))
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1.0,
	})

	resp, err := httpClient.Do(&RequestOptions{Method: "GET", Path: "/test"}, "token")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.RateLimit.RetryAfter != 60*time.Second {
		t.Errorf("expected 60s retry after, got %v", resp.RateLimit.RetryAfter)
	}
}

func TestHTTPClient_NoRateLimitHeaders(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{}`))
	}

	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1.0,
	})

	resp, err := httpClient.Do(&RequestOptions{Method: "GET", Path: "/test"}, "token")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.RateLimit != nil {
		t.Error("expected nil rate limit info when no headers")
	}
}

// TestSanitizeURL_RedactsSecrets: several Threads auth endpoints pass
// access_token / client_secret in the query string, so the debug log path
// must redact them before writing the URL.
func TestSanitizeURL_RedactsSecrets(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    []string // substrings that MUST appear
		notWant []string // substrings that MUST NOT appear
	}{
		{
			name:    "access_token redacted",
			raw:     "https://api.example.com/me?fields=id&access_token=SECRET123",
			want:    []string{"access_token=%5BREDACTED%5D", "fields=id"},
			notWant: []string{"SECRET123"},
		},
		{
			name:    "client_secret redacted",
			raw:     "https://api.example.com/oauth/access_token?client_id=pub&client_secret=S3CR3T&grant_type=client_credentials",
			want:    []string{"client_secret=%5BREDACTED%5D", "client_id=pub"},
			notWant: []string{"S3CR3T"},
		},
		{
			name:    "multiple sensitive params redacted",
			raw:     "https://api.example.com/debug_token?input_token=IT&access_token=AT",
			want:    []string{"input_token=%5BREDACTED%5D", "access_token=%5BREDACTED%5D"},
			notWant: []string{"IT", "AT"},
		},
		{
			name:    "no query string unchanged",
			raw:     "https://api.example.com/me",
			want:    []string{"https://api.example.com/me"},
			notWant: []string{"REDACTED"},
		},
		{
			name: "only non-sensitive params unchanged",
			raw:  "https://api.example.com/me?fields=id,username",
			// Non-sensitive → fast path returns original RawQuery unmodified.
			want:    []string{"fields=id,username"},
			notWant: []string{"REDACTED"},
		},
		{
			name:    "malformed query is fully redacted",
			raw:     "https://api.example.com/me?access_token=SECRET;malformed",
			want:    []string{"REDACTED"},
			notWant: []string{"SECRET"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.raw)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			got := sanitizeURL(u)
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("expected %q to contain %q", got, want)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(got, notWant) {
					t.Errorf("expected %q NOT to contain %q", got, notWant)
				}
			}
		})
	}
}

func TestClientMethodsUseCallerContext(t *testing.T) {
	calls := []struct {
		name string
		call func(ctx context.Context, c *Client) error
	}{
		{"GetMe", func(ctx context.Context, c *Client) error {
			_, err := c.GetMe(ctx)
			return err
		}},
		{"GetUserPosts", func(ctx context.Context, c *Client) error {
			_, err := c.GetUserPosts(ctx, ConvertToUserID("12345"), nil)
			return err
		}},
		{"DeletePost", func(ctx context.Context, c *Client) error {
			_, err := c.DeletePost(ctx, ConvertToPostID("67890"))
			return err
		}},
		{"RefreshToken", func(ctx context.Context, c *Client) error {
			return c.RefreshToken(ctx)
		}},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			var hits int32
			client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&hits, 1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"12345","success":true,"access_token":"new-token","token_type":"bearer","expires_in":3600}`))
			}))
			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			if err := tc.call(ctx, client); err == nil {
				t.Fatal("expected an error for a cancelled context")
			}
			if got := atomic.LoadInt32(&hits); got != 0 {
				t.Errorf("server saw %d requests, want 0", got)
			}
		})
	}
}

func TestHTTPClient_ContextErrorsAreNotTemporary(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()

	tests := []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"canceled", cancelled, context.Canceled},
		{"deadline", expired, context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var attempts int32
			httpClient := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&attempts, 1)
			}), &RetryConfig{MaxRetries: 3, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 2.0})

			start := time.Now()
			_, err := httpClient.Do(&RequestOptions{Method: "GET", Path: "/test", Context: tt.ctx}, "token")
			if !errors.Is(err, tt.want) {
				t.Fatalf("errors.Is(err, %v) = false, err: %v", tt.want, err)
			}
			var netErr *NetworkError
			if !errors.As(err, &netErr) {
				t.Fatalf("expected *NetworkError, got %T", err)
			}
			if netErr.Temporary {
				t.Error("context error marked temporary")
			}
			if n := atomic.LoadInt32(&attempts); n != 0 {
				t.Errorf("server saw %d requests, want 0", n)
			}
			if d := time.Since(start); d > 500*time.Millisecond {
				t.Errorf("retry loop did not stop at once: %v", d)
			}
		})
	}
}

func TestHTTPClient_DeadlineDuringRequestStopsRetries(t *testing.T) {
	var attempts int32
	release := make(chan struct{})
	httpClient := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}), &RetryConfig{MaxRetries: 3, InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, BackoffFactor: 1.0})
	t.Cleanup(func() { close(release) })

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	_, err := httpClient.Do(&RequestOptions{Method: "GET", Path: "/test", Context: ctx}, "token")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("errors.Is(err, DeadlineExceeded) = false, err: %v", err)
	}
	var netErr *NetworkError
	if !errors.As(err, &netErr) || netErr.Temporary {
		t.Fatalf("want non-temporary *NetworkError, got %#v", err)
	}
	if n := atomic.LoadInt32(&attempts); n != 1 {
		t.Errorf("server saw %d requests, want 1", n)
	}
}

func TestHTTPClient_HTTPTimeoutWithLiveContextRetries(t *testing.T) {
	t.Parallel()
	var attempts int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	httpClient := NewHTTPClient(&Config{
		HTTPTimeout: 50 * time.Millisecond,
		Logger:      &noopLogger{},
		RetryConfig: &RetryConfig{MaxRetries: 2, InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, BackoffFactor: 1.0},
		BaseURL:     server.URL,
	}, nil)

	_, err := httpClient.Do(&RequestOptions{Method: "GET", Path: "/test", Context: context.Background()}, "token")
	var netErr *NetworkError
	if !errors.As(err, &netErr) || !netErr.Temporary {
		t.Fatalf("want temporary *NetworkError, got %#v", err)
	}
	if n := atomic.LoadInt32(&attempts); n != 3 {
		t.Errorf("server saw %d requests, want 3", n)
	}
}

func TestHTTPClient_MethodsWithoutContext(t *testing.T) {
	var methods []string
	handler := func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries: 0, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 1.0,
	})

	calls := map[string]func() (*Response, error){
		"GET":    func() (*Response, error) { return httpClient.GET("/test", nil, "token") },
		"POST":   func() (*Response, error) { return httpClient.POST("/test", "body", "token") },
		"PUT":    func() (*Response, error) { return httpClient.PUT("/test", "body", "token") },
		"DELETE": func() (*Response, error) { return httpClient.DELETE("/test", "token") },
	}
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		resp, err := calls[method]()
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", method, err)
		}
		if resp.StatusCode != 200 {
			t.Errorf("%s: expected 200, got %d", method, resp.StatusCode)
		}
	}
	if got := strings.Join(methods, ","); got != "GET,POST,PUT,DELETE" {
		t.Errorf("unexpected request methods %s", got)
	}
}

func TestHTTPClient_BodyReadCancellationIsNetworkError(t *testing.T) {
	t.Parallel()
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(200)
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{
		MaxRetries: 3, InitialDelay: time.Second, MaxDelay: time.Second, BackoffFactor: 2.0,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := httpClient.Do(&RequestOptions{Method: "GET", Path: "/body", Context: ctx}, "token")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("errors.Is(err, context.DeadlineExceeded) = false, err: %v", err)
	}
	var netErr *NetworkError
	if !errors.As(err, &netErr) {
		t.Fatalf("expected *NetworkError, got %T", err)
	}
	if netErr.Temporary {
		t.Error("a cancelled body read must not be temporary")
	}
	if elapsed := time.Since(start); elapsed > 900*time.Millisecond {
		t.Errorf("request retried after cancellation, took %v", elapsed)
	}
}

func TestHTTPClient_BodyReadErrorWithLiveContextIsNetworkError(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(200)
		_, _ = w.Write([]byte("partial"))
	}
	httpClient := newTestHTTPClient(t, http.HandlerFunc(handler), &RetryConfig{MaxRetries: 0})

	_, err := httpClient.Do(&RequestOptions{Method: "GET", Path: "/body", Context: context.Background()}, "token")
	var netErr *NetworkError
	if !errors.As(err, &netErr) {
		t.Fatalf("expected *NetworkError, got %T: %v", err, err)
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("expected io.ErrUnexpectedEOF in chain, got %v", err)
	}
}

func TestHTTPClient_StalledBodyOnWriteIsNotRetried(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	handler := func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(200)
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}
	server := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(server.Close)
	httpClient := NewHTTPClient(&Config{
		HTTPTimeout: 200 * time.Millisecond,
		Logger:      &noopLogger{},
		BaseURL:     server.URL,
		RetryConfig: &RetryConfig{MaxRetries: 3, InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, BackoffFactor: 1.0},
	}, nil)

	_, err := httpClient.Do(&RequestOptions{Method: "POST", Path: "/body", Context: context.Background()}, "token")
	var netErr *NetworkError
	if !errors.As(err, &netErr) {
		t.Fatalf("expected *NetworkError, got %T: %v", err, err)
	}
	if netErr.Temporary {
		t.Error("a failed body read must not be temporary")
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("server received %d requests, want 1", got)
	}
}
