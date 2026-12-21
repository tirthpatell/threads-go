package threads

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

// fastRetries keeps the default number of retries without their waits.
func fastRetries() *RetryConfig {
	return &RetryConfig{MaxRetries: 3, InitialDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond, BackoffFactor: 2}
}

// apiResponse is one canned answer of a fakeAPI.
type apiResponse struct {
	status int
	body   string
}

// fakeAPI answers by "METHOD /path" and records the requests in order. The
// last answer of a route repeats; an unknown route answers 404.
type fakeAPI struct {
	mu     sync.Mutex
	routes map[string][]apiResponse
	calls  []string
	forms  []url.Values
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	key := r.Method + " " + r.URL.Path

	f.mu.Lock()
	f.calls = append(f.calls, key)
	f.forms = append(f.forms, r.Form)
	answer := apiResponse{404, `{"error":{"message":"no such route","code":100}}`}
	if answers := f.routes[key]; len(answers) > 0 {
		answer = answers[0]
		if len(answers) > 1 {
			f.routes[key] = answers[1:]
		}
	}
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(answer.status)
	_, _ = w.Write([]byte(answer.body))
}

// count returns how many requests a route got.
func (f *fakeAPI) count(route string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if call == route {
			n++
		}
	}
	return n
}

// form returns the parameters of the first request to a route.
func (f *fakeAPI) form(route string) url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, call := range f.calls {
		if call == route {
			return f.forms[i]
		}
	}
	return nil
}

// testClient creates a *Client whose HTTP requests go to the given handler.
func testClient(t *testing.T, handler http.Handler) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	config := &Config{
		ClientID:     "test-client-id",
		ClientSecret: "test-client-secret",
		RedirectURI:  "https://example.com/callback",
	}
	config.SetDefaults()
	config.RetryConfig = fastRetries()
	config.BaseURL = server.URL

	client, err := NewClient(config)
	if err != nil {
		t.Fatalf("testClient: %v", err)
	}

	// Set a valid token so methods that require auth work
	err = client.SetTokenInfo(&TokenInfo{
		AccessToken: "test-access-token",
		TokenType:   "Bearer",
		ExpiresAt:   time.Now().Add(24 * time.Hour),
		UserID:      "12345",
		CreatedAt:   time.Now(),
	})
	if err != nil {
		t.Fatalf("testClient SetTokenInfo: %v", err)
	}

	return client
}

// disableRetries turns off retries on the client's HTTP layer so tests that
// exercise error paths don't wait through the backoff schedule.
func disableRetries(client *Client) {
	client.httpClient.mu.Lock()
	retryConfig := *client.httpClient.retryConfig
	retryConfig.MaxRetries = 0
	client.httpClient.retryConfig = &retryConfig
	client.httpClient.mu.Unlock()
}

// overrideConfig applies mutate to a copy of the client's config and installs
// it, mirroring how UpdateConfig swaps in a new immutable snapshot.
func overrideConfig(client *Client, mutate func(cfg *Config)) {
	state := client.getState()
	cfg := state.config.clone()
	mutate(cfg)
	client.state.Store(&clientState{config: cfg, http: state.http})
}

// jsonHandler returns an http.HandlerFunc that responds with the given status and JSON body.
func jsonHandler(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

// newTestHTTPClient creates an HTTPClient pointed at a test server with the given handler and retry config.
func newTestHTTPClient(t *testing.T, handler http.Handler, retryConfig *RetryConfig) *HTTPClient {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	config := &Config{
		HTTPTimeout: 5 * time.Second,
		Logger:      &noopLogger{},
		RetryConfig: retryConfig,
		BaseURL:     server.URL,
	}
	return NewHTTPClient(config, nil)
}

// testClientConfig creates a Config pointed at a test server.
func testClientConfig(t *testing.T, handler http.Handler) *Config {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	config := &Config{
		ClientID:     "test-client-id",
		ClientSecret: "test-client-secret",
		RedirectURI:  "https://example.com/callback",
	}
	config.SetDefaults()
	config.RetryConfig = fastRetries()
	config.BaseURL = server.URL
	return config
}

// testClientWithConfig creates a *Client using the provided config.
func testClientWithConfig(t *testing.T, config *Config) *Client {
	t.Helper()
	client, err := NewClient(config)
	if err != nil {
		t.Fatalf("testClientWithConfig: %v", err)
	}

	err = client.SetTokenInfo(&TokenInfo{
		AccessToken: "test-access-token",
		TokenType:   "Bearer",
		ExpiresAt:   time.Now().Add(24 * time.Hour),
		UserID:      "12345",
		CreatedAt:   time.Now(),
	})
	if err != nil {
		t.Fatalf("testClientWithConfig SetTokenInfo: %v", err)
	}

	return client
}

// newBareClient creates a minimal *Client without an HTTP server for testing pure logic.
func newBareClient(t *testing.T) *Client {
	t.Helper()
	config := NewConfig()
	config.ClientID = "test-client-id"
	config.ClientSecret = "test-client-secret"
	config.RedirectURI = "https://example.com/callback"
	client, err := NewClient(config)
	if err != nil {
		t.Fatalf("newBareClient: %v", err)
	}
	return client
}

// testClientNoAuth creates a *Client without a token set (unauthenticated).
func testClientNoAuth(t *testing.T, handler http.Handler) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	config := &Config{
		ClientID:     "test-client-id",
		ClientSecret: "test-client-secret",
		RedirectURI:  "https://example.com/callback",
	}
	config.SetDefaults()
	config.RetryConfig = fastRetries()
	config.BaseURL = server.URL

	client, err := NewClient(config)
	if err != nil {
		t.Fatalf("testClientNoAuth: %v", err)
	}
	return client
}

// noopLogger is a no-op Logger implementation for tests.
type noopLogger struct{}

func (n *noopLogger) Debug(msg string, fields ...any) {}
func (n *noopLogger) Info(msg string, fields ...any)  {}
func (n *noopLogger) Warn(msg string, fields ...any)  {}
func (n *noopLogger) Error(msg string, fields ...any) {}
