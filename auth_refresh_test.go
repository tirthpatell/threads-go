package threads

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const refreshRoute = "GET /refresh_access_token"

// setToken gives the client a token that expires in d.
func setToken(t *testing.T, c *Client, token string, d time.Duration) {
	t.Helper()
	err := c.SetTokenInfo(&TokenInfo{AccessToken: token, UserID: "12345", ExpiresAt: time.Now().Add(d), CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
}

// TestShortLivedTokenIsUsable: a short-lived token expires in an hour and the
// API refuses to refresh it, so a failed refresh must not fail the request.
func TestShortLivedTokenIsUsable(t *testing.T) {
	api := &fakeAPI{routes: map[string][]apiResponse{
		"POST /oauth/access_token": {{200, `{"access_token":"short","token_type":"bearer","user_id":12345}`}},
		refreshRoute:               {{400, `{"error":{"message":"Session key invalid","code":452}}`}},
		"GET /12345":               {{200, `{"id":"12345","username":"u","name":"N","is_verified":true}`}},
	}}
	client, err := NewClient(testClientConfig(t, api))
	if err != nil {
		t.Fatal(err)
	}
	if err := client.ExchangeCodeForToken(context.Background(), "code#_", "s", "s"); err != nil {
		t.Fatal(err)
	}
	if got := api.form("POST /oauth/access_token").Get("code"); got != "code" {
		t.Errorf("code = %q, want it without the #_ suffix", got)
	}

	for i := 0; i < 3; i++ {
		me, err := client.GetMe(context.Background())
		if err != nil {
			t.Fatalf("call %d after login failed: %v", i+1, err)
		}
		if me.Name != "N" || !me.IsVerified {
			t.Errorf("name or is_verified lost: %+v", me)
		}
	}
	if got := api.count(refreshRoute); got != 1 {
		t.Errorf("refresh requests = %d, want 1: a refused refresh is not repeated at once", got)
	}
}

func TestEnsureValidToken_ParallelCallersRefreshOnce(t *testing.T) {
	tests := []struct {
		name      string
		expiresIn time.Duration
		status    int
		wantErr   bool
	}{
		{"expiring, refresh works", 30 * time.Minute, 200, false},
		{"expiring, refresh fails", 30 * time.Minute, 400, false},
		{"expired, refresh works", -time.Minute, 200, false},
		{"expired, refresh fails", -time.Minute, 400, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var refreshes atomic.Int32
			release := make(chan struct{})
			client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				refreshes.Add(1)
				<-release
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"access_token":"new","token_type":"bearer","expires_in":5184000}`))
			}))
			setToken(t, client, "old", tt.expiresIn)

			var wg sync.WaitGroup
			var failed atomic.Int32
			for i := 0; i < 20; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if client.EnsureValidToken(context.Background()) != nil {
						failed.Add(1)
					}
				}()
			}
			time.Sleep(50 * time.Millisecond) // let them all queue up
			close(release)
			wg.Wait()

			if got := refreshes.Load(); got != 1 {
				t.Errorf("refresh requests = %d, want 1", got)
			}
			if tt.wantErr != (failed.Load() == 20) || (!tt.wantErr && failed.Load() != 0) {
				t.Errorf("%d of 20 callers failed, wantErr %v", failed.Load(), tt.wantErr)
			}
		})
	}
}

func TestEnsureValidToken_WaitEndsWithContext(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(400)
	}))
	setToken(t, client, "old", -time.Minute)

	first := make(chan error, 1)
	go func() { first <- client.EnsureValidToken(context.Background()) }()
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := client.EnsureValidToken(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the caller's deadline", err)
	}
	close(release)
	if err := <-first; err == nil {
		t.Error("the refused refresh of an expired token must be an error")
	}
}

// TestEnsureValidToken_CancelledCallerDoesNotStopTheRefresh: a token that misses
// its refresh is lost, so the refresh outlives the caller that started it.
func TestEnsureValidToken_CancelledCallerDoesNotStopTheRefresh(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte(`{"access_token":"new","token_type":"bearer","expires_in":5184000}`))
	}))
	setToken(t, client, "old", 30*time.Minute)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	if err := client.EnsureValidToken(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	close(release)
	waitForToken(t, client, "new")
}

// waitForToken waits for a refresh in the background.
func waitForToken(t *testing.T, client *Client, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); client.GetAccessToken() != want; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("token = %q, want %q", client.GetAccessToken(), want)
		}
	}
}

// TestEnsureValidToken_SlowRefreshStillArrives: the caller's deadline is shorter
// than the refresh takes. The caller goes on with the old token, and the new one
// is there soon after.
func TestEnsureValidToken_SlowRefreshStillArrives(t *testing.T) {
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/refresh_access_token" {
			time.Sleep(300 * time.Millisecond)
			_, _ = w.Write([]byte(`{"access_token":"new","token_type":"bearer","expires_in":5184000}`))
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer old" {
			t.Errorf("request sent with %q", got)
		}
		_, _ = w.Write([]byte(`{"id":"1"}`))
	}))
	setToken(t, client, "old", 30*time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if _, err := client.GetPost(ctx, "1"); err != nil {
		t.Error(err)
	}
	waitForToken(t, client, "new")
}

// TestEnsureValidToken_ExpiresWhileWaiting: the token lasts for less time than
// the caller waits for its refresh, so the wait must not end with the old token.
func TestEnsureValidToken_ExpiresWhileWaiting(t *testing.T) {
	t.Parallel()
	for name, status := range map[string]int{"refresh arrives": 200, "refresh is refused": 400} {
		t.Run(name, func(t *testing.T) {
			var refreshes, sentExpired atomic.Int32
			client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/refresh_access_token" {
					if refreshes.Add(1) == 1 {
						time.Sleep(600 * time.Millisecond)
					}
					w.WriteHeader(status)
					_, _ = w.Write([]byte(`{"access_token":"new","token_type":"bearer","expires_in":5184000}`))
					return
				}
				if r.Header.Get("Authorization") == "Bearer old" {
					sentExpired.Add(1)
				}
				_, _ = w.Write([]byte(`{"id":"1"}`))
			}))
			setToken(t, client, "old", 200*time.Millisecond)

			ctx, cancel := context.WithTimeout(context.Background(), time.Second) // waits 0.5 s
			defer cancel()
			_, err := client.GetPost(ctx, "1")
			if (err == nil) != (status == 200) {
				t.Errorf("err = %v", err)
			}
			if sentExpired.Load() != 0 {
				t.Error("the request was sent with the expired token")
			}
		})
	}
}

// TestEnsureValidToken_RefreshIsRetried: one failed answer must not cost a token
// that is about to expire its last refresh.
func TestEnsureValidToken_RefreshIsRetried(t *testing.T) {
	client := testClient(t, &fakeAPI{routes: map[string][]apiResponse{
		refreshRoute: {{500, ``}, {200, `{"access_token":"new","token_type":"bearer","expires_in":5184000}`}},
	}})
	setToken(t, client, "old", 3*time.Second)
	if err := client.EnsureValidToken(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := client.GetAccessToken(); got != "new" {
		t.Errorf("token = %q, want the refreshed one", got)
	}
}

func TestRefreshState_RetryDelay(t *testing.T) {
	answer := func(status int, transient bool, err error) error {
		setErrorMetadata(err, transient, status, 0)
		return tokenRequestError(context.Background(), "", err)
	}
	refused := answer(400, false, NewValidationError(452, "", "", ""))
	tests := []struct {
		name string
		err  error
		left time.Duration
		want time.Duration
	}{
		{"refused", refused, time.Hour, tokenRefreshRefusedDelay},
		{"refused token as a server error", answer(500, false, NewAuthenticationError(190, "", "")), time.Hour, tokenRefreshRefusedDelay},
		{"server error", answer(503, false, NewAPIError(2, "", "", "")), time.Hour, tokenRefreshFailedDelay},
		{"transient", answer(400, true, NewValidationError(2, "", "", "")), time.Hour, tokenRefreshFailedDelay},
		{"rate limit", answer(403, false, NewRateLimitError(4, "", "", 0)), time.Hour, tokenRefreshFailedDelay},
		{"no connection", NewNetworkError(0, "", "", false), time.Hour, tokenRefreshFailedDelay},
		{"about to expire", refused, 4 * time.Second, 2 * time.Second},
	}
	for _, tt := range tests {
		var state refreshState
		state.failed(TokenInfo{AccessToken: "token", ExpiresAt: time.Now().Add(tt.left)}, tt.err)
		if state.retryAfter > tt.want || state.retryAfter < tt.want-time.Second {
			t.Errorf("%s: retry after %s, want %s", tt.name, state.retryAfter, tt.want)
		}
	}
}

// TestEnsureValidToken_LostRequestIsRetried: the first refresh request gets no
// answer. The refresh must last long enough for the retry after its timeout.
func TestEnsureValidToken_LostRequestIsRetried(t *testing.T) {
	if tokenRefreshTimeout < 2*DefaultHTTPTimeout {
		t.Errorf("a refresh is limited to %s, too short for a retry after the default timeout of %s", tokenRefreshTimeout, DefaultHTTPTimeout)
	}
	var requests atomic.Int32
	config := testClientConfig(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"new","token_type":"bearer","expires_in":5184000}`))
	}))
	config.HTTPTimeout = 100 * time.Millisecond
	client := testClientWithConfig(t, config)
	setToken(t, client, "old", 30*time.Minute)
	if err := client.EnsureValidToken(context.Background()); err != nil || client.GetAccessToken() != "new" {
		t.Errorf("token = %q, err = %v; want the refreshed one", client.GetAccessToken(), err)
	}
}

// panickingStorage fails the way a closed database can.
type panickingStorage struct{ MemoryTokenStorage }

func (*panickingStorage) Store(*TokenInfo) error { panic("storage closed") }

// TestEnsureValidToken_StoragePanics: the refresh runs in a goroutine of the
// library, where the caller cannot recover a panic.
func TestEnsureValidToken_StoragePanics(t *testing.T) {
	config := testClientConfig(t, jsonHandler(200, `{"access_token":"new","token_type":"bearer","expires_in":5184000}`))
	storage := &panickingStorage{}
	storage.token = &TokenInfo{AccessToken: "old", UserID: "12345", ExpiresAt: time.Now().Add(30 * time.Minute)}
	config.TokenStorage = storage
	client, err := NewClient(config)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := client.EnsureValidToken(context.Background()); err != nil {
			t.Errorf("call %d: %v", i+1, err)
		}
	}
}

// TestGetJSON_TokenAndHostMatch: a token set together with a new BaseURL while a
// request waits for a refresh must not reach the old host.
func TestGetJSON_TokenAndHostMatch(t *testing.T) {
	newHost := testClientConfig(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer new-host-token" {
			t.Errorf("new host got %q", got)
		}
		_, _ = w.Write([]byte(`{"id":"1"}`))
	}))
	var client *Client
	client = testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/refresh_access_token" {
			t.Errorf("old host got %s with %q", r.URL.Path, r.Header.Get("Authorization"))
			return
		}
		if err := client.UpdateConfig(newHost); err != nil {
			t.Error(err)
		}
		setToken(t, client, "new-host-token", 100*time.Hour)
		w.WriteHeader(400)
	}))
	setToken(t, client, "old", 30*time.Minute)
	if _, err := client.GetPost(context.Background(), "1"); err != nil {
		t.Error(err)
	}
}

// TestRefreshToken_TokenChangedMeanwhile: a refresh answer must not replace a
// token that was cleared or set for another user while the request ran.
func TestRefreshToken_TokenChangedMeanwhile(t *testing.T) {
	for name, change := range map[string]func(*Client) error{
		"cleared": (*Client).ClearToken,
		"replaced": func(c *Client) error {
			return c.SetTokenInfo(&TokenInfo{AccessToken: "other", UserID: "999", ExpiresAt: time.Now().Add(time.Hour)})
		},
	} {
		t.Run(name, func(t *testing.T) {
			var client *Client
			client = testClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if err := change(client); err != nil {
					t.Error(err)
				}
				_, _ = w.Write([]byte(`{"access_token":"refreshed","token_type":"bearer","expires_in":5184000}`))
			}))
			if err := client.RefreshToken(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := client.GetAccessToken(); got == "refreshed" {
				t.Error("the refresh answer replaced the newer token")
			}
		})
	}
}

func TestTokenEndpoints_EmptyTokenKeepsTheOldOne(t *testing.T) {
	client := testClient(t, jsonHandler(200, `{}`))
	for name, call := range map[string]func(context.Context) error{
		"refresh":    client.RefreshToken,
		"long-lived": client.GetLongLivedToken,
		"exchange": func(ctx context.Context) error {
			return client.ExchangeCodeForToken(ctx, "code", "s", "s")
		},
	} {
		if err := call(context.Background()); !IsAPIError(err) {
			t.Errorf("%s: err = %v, want an APIError", name, err)
		}
	}
	if got := client.GetAccessToken(); got != "test-access-token" {
		t.Errorf("token = %q, want the old one", got)
	}
}

func TestTokenRequestError(t *testing.T) {
	t.Run("refused code is not temporary", func(t *testing.T) {
		client := testClient(t, jsonHandler(400, `{"error_type":"OAuthException","code":400,"error_message":"Matching code was not found or was already used"}`))
		err := client.ExchangeCodeForToken(context.Background(), "used", "s", "s")
		var netErr *NetworkError
		if !errors.As(err, &netErr) || netErr.Temporary {
			t.Errorf("err = %#v, want a NetworkError that is not temporary", err)
		}
		var valErr *ValidationError
		if !errors.As(err, &valErr) || valErr.Message != "Matching code was not found or was already used" {
			t.Errorf("err = %v, want the API's message", err)
		}
	})
	t.Run("server error is temporary", func(t *testing.T) {
		client := testClient(t, jsonHandler(503, ``))
		var netErr *NetworkError
		if err := client.RefreshToken(context.Background()); !errors.As(err, &netErr) || !netErr.Temporary {
			t.Errorf("err = %#v, want a temporary NetworkError", err)
		}
	})
}

// TestGetTokenDebugInfo_ConcurrentWriter deadlocked when GetTokenDebugInfo took
// the read lock twice with a writer waiting in between.
func TestGetTokenDebugInfo_ConcurrentWriter(t *testing.T) {
	client := testClient(t, jsonHandler(200, `{}`))
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(3)
			go func() {
				defer wg.Done()
				for j := 0; j < 2000; j++ {
					client.GetTokenDebugInfo()
				}
			}()
			go func() {
				defer wg.Done()
				for j := 0; j < 2000; j++ {
					_ = client.SetTokenInfo(&TokenInfo{AccessToken: "x", ExpiresAt: time.Now().Add(time.Hour)})
				}
			}()
			go func() { // the memory storage is shared with SetTokenInfo
				defer wg.Done()
				for j := 0; j < 200; j++ {
					_ = client.LoadTokenFromStorage()
				}
			}()
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("deadlock")
	}
}

// emptyStorage has no token and reports no error either.
type emptyStorage struct{}

func (emptyStorage) Store(*TokenInfo) error    { return nil }
func (emptyStorage) Load() (*TokenInfo, error) { return nil, nil }
func (emptyStorage) Delete() error             { return nil }

func TestTokenStorage_NilToken(t *testing.T) {
	config := testClientConfig(t, http.NotFoundHandler())
	config.TokenStorage = emptyStorage{}
	client, err := NewClient(config)
	if err != nil {
		t.Fatal(err)
	}
	if client.IsAuthenticated() {
		t.Error("client has a token")
	}
	if err := client.LoadTokenFromStorage(); !IsAuthenticationError(err) {
		t.Errorf("err = %v, want an AuthenticationError", err)
	}
}

func TestNewClientWithToken_RefusedTokenIsNotStored(t *testing.T) {
	storage := &MemoryTokenStorage{}
	_ = storage.Store(&TokenInfo{AccessToken: "good", ExpiresAt: time.Now().Add(1000 * time.Hour)})
	config := testClientConfig(t, jsonHandler(400, `{"error":{"message":"bad","code":190}}`))
	config.TokenStorage = storage

	if _, err := NewClientWithToken("bad", config); !IsAuthenticationError(err) {
		t.Fatalf("err = %v, want an AuthenticationError", err)
	}
	if token, _ := storage.Load(); token.AccessToken != "good" {
		t.Errorf("stored token = %q, want the good one", token.AccessToken)
	}
}

func TestSetTokenFromDebugInfo_NoExpiry(t *testing.T) {
	client := testClient(t, http.NotFoundHandler())
	var debug DebugTokenResponse
	debug.Data.IsValid = true
	debug.Data.UserID = "1"
	if err := client.SetTokenFromDebugInfo("token", &debug); err != nil {
		t.Fatal(err)
	}
	if client.IsTokenExpired() {
		t.Error("a valid token without an expiry counts as expired")
	}
}

func TestRetryConfig_UnsetValuesGetDefaults(t *testing.T) {
	tests := []struct {
		name string
		in   *RetryConfig
		want RetryConfig
	}{
		{"nil", nil, defaultRetryConfig()},
		{"retries off", &RetryConfig{}, RetryConfig{0, time.Second, 30 * time.Second, 2}},
		{"only retries", &RetryConfig{MaxRetries: 5}, RetryConfig{5, time.Second, 30 * time.Second, 2}},
		{"short max delay", &RetryConfig{MaxDelay: 10 * time.Millisecond}, RetryConfig{0, 10 * time.Millisecond, 10 * time.Millisecond, 2}},
		{"long initial delay", &RetryConfig{InitialDelay: time.Minute}, RetryConfig{0, time.Minute, time.Minute, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := &Config{ClientID: "a", ClientSecret: "b", RedirectURI: "https://example.com", RetryConfig: tt.in}
			client, err := NewClient(config)
			if err != nil {
				t.Fatal(err)
			}
			if got := *client.GetConfig().RetryConfig; got != tt.want {
				t.Errorf("RetryConfig = %+v, want %+v", got, tt.want)
			}
		})
	}
	_, err := NewClient(&Config{ClientID: "a", ClientSecret: "b", RedirectURI: "https://example.com", RetryConfig: &RetryConfig{InitialDelay: -1}})
	if err == nil || !strings.Contains(err.Error(), "InitialDelay") {
		t.Errorf("err = %v, want a refusal of the negative delay", err)
	}
}

func TestConfig_ShareToInstagramScope(t *testing.T) {
	config := testClientConfig(t, http.NotFoundHandler())
	config.Scopes = []string{"threads_basic", "threads_share_to_instagram"}
	if err := config.Validate(); err != nil {
		t.Error(err)
	}
	if err := NewConfigValidator().Validate(config); err != nil {
		t.Error(err)
	}
}

// TestEnsureValidToken_SlowRefreshLeavesTimeForTheRequest: the token works for
// another 30 minutes, so a refresh endpoint that hangs must not use up the time
// of the callers.
func TestEnsureValidToken_SlowRefreshLeavesTimeForTheRequest(t *testing.T) {
	var refreshes atomic.Int32
	release := make(chan struct{})
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/refresh_access_token" {
			refreshes.Add(1)
			<-release
			return
		}
		_, _ = w.Write([]byte(`{"id":"1"}`))
	}))
	defer close(release)
	setToken(t, client, "old", 30*time.Minute)

	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		if _, err := client.GetPost(ctx, "1"); err != nil {
			t.Errorf("call %d: %v", i+1, err)
		}
		cancel()
	}
	if got := refreshes.Load(); got != 1 {
		t.Errorf("refresh requests = %d, want 1", got)
	}
}

func TestEnsureValidToken_ClearedDuringRefresh(t *testing.T) {
	var client *Client
	api := &fakeAPI{}
	client = testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/refresh_access_token" {
			_ = client.ClearToken()
			_, _ = w.Write([]byte(`{"access_token":"new","token_type":"bearer","expires_in":5184000}`))
			return
		}
		api.ServeHTTP(w, r)
	}))
	setToken(t, client, "old", 30*time.Minute)

	if _, err := client.GetPost(context.Background(), "1"); !IsAuthenticationError(err) {
		t.Errorf("err = %v, want an AuthenticationError", err)
	}
	if len(api.calls) != 0 {
		t.Errorf("sent %v without a token", api.calls)
	}
}
