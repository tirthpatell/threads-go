// Package threads provides a comprehensive Go client for the Threads API by Meta.
//
// The Threads API allows developers to build applications that interact with
// Threads, Meta's social media platform. This package provides a clean, idiomatic
// Go interface for all Threads API endpoints including authentication, posts,
// users, replies, insights, and more.
//
// # Quick Start
//
// For users with an existing access token:
//
//	client, err := threads.NewClientWithToken("your-access-token", &threads.Config{
//		ClientID:     "your-client-id",
//		ClientSecret: "your-client-secret",
//		RedirectURI:  "https://yourapp.com/callback",
//	})
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	// Create a post
//	post, err := client.CreateTextPost(ctx, &threads.TextPostContent{
//		Text: "Hello from Go!",
//	})
//
// For OAuth 2.0 authentication flow:
//
//	config := &threads.Config{
//		ClientID:     "your-client-id",
//		ClientSecret: "your-client-secret",
//		RedirectURI:  "https://yourapp.com/callback",
//		Scopes:       []string{"threads_basic", "threads_content_publish"},
//	}
//
//	client, err := threads.NewClient(config)
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	// Get authorization URL and persist the returned state in the user's session
//	authURL, state, err := client.GetAuthURL(config.Scopes)
//	// Direct user to authURL. On the callback, exchange the code AND verify state:
//	err = client.ExchangeCodeForToken(ctx, code, state, receivedState)
//
// For complete API documentation: https://developers.facebook.com/documentation/threads
package threads

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// clientState couples a configuration with the transport snapshot installed
// for it. The two must be loaded together: a request that reads credentials
// from config and then separately snapshots the transport could send old
// credentials to a BaseURL installed by a concurrent UpdateConfig.
type clientState struct {
	config *Config
	http   httpConfigSnapshot
}

// Client provides access to the Threads API with thread-safe operations.
// It implements the ClientInterface and all its composed interfaces.
//
// state is stored in an atomic.Pointer because UpdateConfig can swap it while
// other goroutines are mid-request. The pointed-to clientState is never
// mutated after being stored, so readers can dereference the loaded pointer
// without holding mu. Readers must go through getState/getConfig.
type Client struct {
	state        atomic.Pointer[clientState]
	httpClient   *HTTPClient
	rateLimiter  *RateLimiter
	accessToken  string
	tokenInfo    *TokenInfo
	tokenStorage TokenStorage
	mu           sync.RWMutex // Protects token-related fields

	refresh refreshState
}

// refreshState coordinates the token refreshes of EnsureValidToken. Whoever
// holds the one slot of sem refreshes; the other fields belong to the holder.
type refreshState struct {
	sem        chan struct{}
	failedFor  string // Token of the last failed refresh
	failedAt   time.Time
	retryAfter time.Duration
	err        error
}

const (
	// tokenRefreshWindow is how long before its expiry a token is refreshed
	tokenRefreshWindow = time.Hour
	// tokenRefreshTimeout limits the refresh of a token that still works, retries
	// included
	tokenRefreshTimeout = 2 * time.Minute
	// tokenRefreshMaxWait is how long a request waits for that refresh
	tokenRefreshMaxWait = 10 * time.Second
	// tokenRefreshRefusedDelay is the wait before the next refresh of a token
	// that still works, after the API refused one
	tokenRefreshRefusedDelay = 5 * time.Minute
	// tokenRefreshFailedDelay is the same after any other failure
	tokenRefreshFailedDelay = 30 * time.Second
	// longLivedTokenLifetime is assumed when the API gives no expiry
	longLivedTokenLifetime = 60 * 24 * time.Hour
)

// getState returns the client's current configuration together with the
// transport snapshot it was installed with. The returned value is owned by the
// client and must not be modified.
func (c *Client) getState() *clientState {
	return c.state.Load()
}

// getConfig returns the client's current configuration. The returned value is
// owned by the client and must not be modified.
func (c *Client) getConfig() *Config {
	return c.getState().config
}

// Config holds configuration settings for the Threads API client.
// Required fields: ClientID, ClientSecret, RedirectURI.
// All other fields have sensible defaults.
type Config struct {
	// ClientID is your Threads app's client ID (required).
	// This is provided when you create a Threads app in the Meta Developer Console.
	ClientID string

	// ClientSecret is your Threads app's client secret (required).
	// This is provided when you create a Threads app in the Meta Developer Console.
	// Keep this secret and never expose it in client-side code.
	ClientSecret string

	// RedirectURI is the URI where users will be redirected after authorization (required).
	// This must match exactly with the redirect URI configured in your app settings.
	// Must be a valid HTTP or HTTPS URL.
	RedirectURI string

	// Scopes defines the permissions your app is requesting (optional).
	// Default: basic, content_publish, manage_insights, manage_replies and
	// read_replies.
	// Available scopes include:
	// - threads_basic: Basic profile access
	// - threads_content_publish: Create and publish posts
	// - threads_manage_insights: Access analytics data
	// - threads_manage_replies: Manage replies and conversations
	// - threads_read_replies: Read replies to posts
	// - threads_manage_mentions: Manage mentions
	// - threads_keyword_search: Search functionality
	// - threads_delete: Delete posts
	// - threads_location_tagging: Location services
	// - threads_profile_discovery: Public profile lookup
	// - threads_share_to_instagram: Share posts to Instagram Stories
	Scopes []string

	// HTTPTimeout sets the timeout for HTTP requests (optional).
	// Default: 30 seconds, also when set to 0. For no timeout, set HTTPClient.
	HTTPTimeout time.Duration

	// HTTPClient is the HTTP client used for every request, including the
	// token and OAuth endpoints (optional). Set it to route requests through
	// a custom transport, for example a per-account proxy.
	// If nil, the library builds its own client with HTTPTimeout.
	// A supplied client is used as given and never modified. HTTPTimeout does
	// not apply to it, so set the client's own Timeout if you need one.
	HTTPClient *http.Client

	// RetryConfig configures retry behavior for failed requests (optional).
	// If nil, default retry configuration will be used. Delays and factor left
	// at 0 get their defaults, so &RetryConfig{} turns retries off.
	RetryConfig *RetryConfig

	// MaxResponseBodySize is the maximum number of response-body bytes retained
	// in memory (optional). Default: 16 MiB.
	MaxResponseBodySize int64

	// Logger provides structured logging for debugging and monitoring (optional).
	// If nil, no logging will be performed. Implement the Logger interface
	// to provide custom logging behavior.
	Logger Logger

	// TokenStorage provides persistent token storage (optional).
	// If nil, tokens will be stored in memory only and lost when the client
	// is destroyed. Implement the TokenStorage interface for persistence.
	TokenStorage TokenStorage

	// BaseURL is the base URL for the Threads API (optional).
	// Default: "https://graph.threads.net". Only change this for testing
	// or if using a proxy/gateway. Plaintext http:// is rejected unless the
	// host is a loopback address or AllowInsecureBaseURL is set.
	BaseURL string

	// AllowInsecureBaseURL permits a plaintext http:// BaseURL pointing at a
	// non-loopback host (optional). Default: false. Set this only when TLS is
	// terminated by a trusted proxy or gateway on a private network; access
	// tokens are sent in cleartext to whatever BaseURL names.
	AllowInsecureBaseURL bool

	// UserAgent is the User-Agent header sent with requests (optional).
	// Default: "threads-go/<version>". Customize this to identify your application.
	UserAgent string

	// Debug has no effect in the library, which sends every message to Logger
	// and leaves filtering by level to it (optional). Your own code can read it,
	// for example to pick the level.
	Debug bool

	// ContainerPollInterval is how long the publishing methods wait between
	// checks of a new container's status before publishing it (optional).
	// Default: 0, which means DefaultContainerPollInterval (1 second).
	// Image and text containers are often ready in less than a second, so a
	// shorter interval publishes those posts sooner at the cost of a few more
	// status requests. Whatever the interval, the methods stop checking after
	// ContainerPollTimeout. Allowed values: 100 milliseconds to 1 second, or to
	// 1 minute when ContainerPollTimeout is longer than its default.
	ContainerPollInterval time.Duration

	// ContainerPollTimeout is how long the publishing methods wait for a new
	// container before they return a ContainerTimeoutError (optional).
	// Default: 0, which means about 30 seconds. Long videos can take several
	// minutes; Meta recommends checking once a minute for up to 5 minutes.
	// The time the checks themselves take comes on top.
	ContainerPollTimeout time.Duration

	// SkipPostFetch skips fetching a post again after publishing it (optional).
	// Default: false. By default every method that publishes a post (the
	// Create*Post methods, PublishContainer, CreateQuotePost, CreateReply,
	// ReplyToPost and RepostPost) fetches the new post with GetPost and returns
	// it, or a PostFetchError if only that fetch failed. When true, they return
	// a Post holding only what the publish response says, the ID and
	// ShareToInstagramStatus, which saves one request per post.
	SkipPostFetch bool
}

// RetryConfig defines retry behavior for failed requests with exponential backoff.
type RetryConfig struct {
	// MaxRetries is the maximum number of retry attempts (default: 3).
	// Set to 0 to disable retries. Higher values provide more resilience
	// but may increase latency for failing requests.
	MaxRetries int

	// InitialDelay is the delay before the first retry attempt (default: 1 second).
	// This delay is multiplied by BackoffFactor for subsequent retries.
	InitialDelay time.Duration

	// MaxDelay is the maximum delay between retry attempts (default: 30 seconds).
	// This prevents exponential backoff from creating excessively long delays.
	MaxDelay time.Duration

	// BackoffFactor is the multiplier for exponential backoff (default: 2.0).
	// Each retry delay is calculated as: min(InitialDelay * BackoffFactor^attempt, MaxDelay)
	BackoffFactor float64
}

// withDefaults returns a copy of r with the default for every unset delay and
// factor, or the default configuration if r is nil. MaxRetries is kept, as 0
// means no retries.
func (r *RetryConfig) withDefaults() *RetryConfig {
	defaults := defaultRetryConfig()
	if r == nil {
		return &defaults
	}
	filled := *r
	if filled.MaxDelay == 0 {
		filled.MaxDelay = defaults.MaxDelay
		if filled.InitialDelay > filled.MaxDelay {
			filled.MaxDelay = filled.InitialDelay
		}
	}
	if filled.InitialDelay == 0 {
		filled.InitialDelay = defaults.InitialDelay
		if filled.InitialDelay > filled.MaxDelay && filled.MaxDelay > 0 {
			filled.InitialDelay = filled.MaxDelay
		}
	}
	if filled.BackoffFactor == 0 {
		filled.BackoffFactor = defaults.BackoffFactor
	}
	return &filled
}

// Logger interface for structured logging.
type Logger interface {
	// Debug logs debug-level messages with optional structured fields.
	// Used for detailed tracing and development debugging.
	Debug(msg string, fields ...any)

	// Info logs informational messages with optional structured fields.
	// Used for general operational information.
	Info(msg string, fields ...any)

	// Warn logs warning messages with optional structured fields.
	// Used for potentially problematic situations that don't prevent operation.
	Warn(msg string, fields ...any)

	// Error logs error messages with optional structured fields.
	// Used for error conditions that may affect functionality.
	Error(msg string, fields ...any)
}

// TokenStorage interface for storing and retrieving tokens.
// The default MemoryTokenStorage loses tokens when the application terminates.
type TokenStorage interface {
	// Store saves a token to persistent storage.
	// Should return an error if the token cannot be saved.
	Store(token *TokenInfo) error

	// Load retrieves a token from persistent storage.
	// Should return an error if no token is found or cannot be loaded.
	Load() (*TokenInfo, error)

	// Delete removes a token from persistent storage.
	// Should return an error if the token cannot be deleted.
	Delete() error
}

// TokenInfo holds information about the current token
type TokenInfo struct {
	AccessToken string    `json:"access_token"`
	TokenType   string    `json:"token_type"`
	ExpiresAt   time.Time `json:"expires_at"`
	UserID      string    `json:"user_id"`
	CreatedAt   time.Time `json:"created_at"`
}

// normalized returns a copy with a canonical TokenType, leaving the receiver
// untouched. Tokens reach the client from several places — the token
// endpoints, persisted storage written by older versions, callers building
// TokenInfo by hand — and every one of them goes through here.
func (t *TokenInfo) normalized() *TokenInfo {
	c := *t
	c.TokenType = normalizeTokenType(c.TokenType)
	return &c
}

// expiresWithin reports whether the token is expired d from now. A nil token
// counts as expired.
func (t *TokenInfo) expiresWithin(d time.Duration) bool {
	return t == nil || time.Now().Add(d).After(t.ExpiresAt)
}

// MemoryTokenStorage provides in-memory token storage (default).
// It is safe for concurrent use.
type MemoryTokenStorage struct {
	mu    sync.RWMutex
	token *TokenInfo
}

// Store saves the token in memory
func (m *MemoryTokenStorage) Store(token *TokenInfo) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.token = token
	return nil
}

// Load retrieves the token from memory
func (m *MemoryTokenStorage) Load() (*TokenInfo, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.token == nil {
		return nil, NewAuthenticationError(401, "No token stored", "Token not found in memory storage")
	}
	return m.token, nil
}

// Delete removes the token from memory
func (m *MemoryTokenStorage) Delete() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.token = nil
	return nil
}

// NewConfig creates a new configuration with sensible defaults.
func NewConfig() *Config {
	return &Config{
		Scopes: []string{"threads_basic",
			"threads_content_publish",
			"threads_manage_replies",
			"threads_manage_insights",
			"threads_read_replies",
			"threads_manage_mentions",
			"threads_keyword_search",
			"threads_delete",
			"threads_location_tagging",
			"threads_profile_discovery"},
		HTTPTimeout: 30 * time.Second,
		RetryConfig: &RetryConfig{
			MaxRetries:    3,
			InitialDelay:  1 * time.Second,
			MaxDelay:      30 * time.Second,
			BackoffFactor: 2.0,
		},
		MaxResponseBodySize: DefaultMaxResponseBodySize,
		BaseURL:             "https://graph.threads.net",
		UserAgent:           DefaultUserAgent,
		Debug:               false,
	}
}

// NewConfigFromEnv creates a new configuration from environment variables.
// Required: THREADS_CLIENT_ID, THREADS_CLIENT_SECRET, THREADS_REDIRECT_URI.
func NewConfigFromEnv() (*Config, error) {
	config := NewConfig()

	// Required environment variables
	clientID := os.Getenv("THREADS_CLIENT_ID")
	if clientID == "" {
		return nil, fmt.Errorf("THREADS_CLIENT_ID environment variable is required")
	}
	config.ClientID = clientID

	clientSecret := os.Getenv("THREADS_CLIENT_SECRET")
	if clientSecret == "" {
		return nil, fmt.Errorf("THREADS_CLIENT_SECRET environment variable is required")
	}
	config.ClientSecret = clientSecret

	redirectURI := os.Getenv("THREADS_REDIRECT_URI")
	if redirectURI == "" {
		return nil, fmt.Errorf("THREADS_REDIRECT_URI environment variable is required")
	}
	config.RedirectURI = redirectURI

	// Optional environment variables
	if scopes := os.Getenv("THREADS_SCOPES"); scopes != "" {
		config.Scopes = strings.Split(scopes, ",")
		// Trim whitespace from each scope
		for i, scope := range config.Scopes {
			config.Scopes[i] = strings.TrimSpace(scope)
		}
	}

	if timeout := os.Getenv("THREADS_HTTP_TIMEOUT"); timeout != "" {
		if duration, err := time.ParseDuration(timeout); err == nil {
			config.HTTPTimeout = duration
		}
	}

	if baseURL := os.Getenv("THREADS_BASE_URL"); baseURL != "" {
		config.BaseURL = baseURL
	}

	if userAgent := os.Getenv("THREADS_USER_AGENT"); userAgent != "" {
		config.UserAgent = userAgent
	}

	if debug := os.Getenv("THREADS_DEBUG"); debug != "" {
		if debugBool, err := strconv.ParseBool(debug); err == nil {
			config.Debug = debugBool
		}
	}

	// Retry configuration from environment
	if maxRetries := os.Getenv("THREADS_MAX_RETRIES"); maxRetries != "" {
		if retries, err := strconv.Atoi(maxRetries); err == nil && retries >= 0 {
			config.RetryConfig.MaxRetries = retries
		}
	}

	if initialDelay := os.Getenv("THREADS_INITIAL_DELAY"); initialDelay != "" {
		if delay, err := time.ParseDuration(initialDelay); err == nil {
			config.RetryConfig.InitialDelay = delay
		}
	}

	if maxDelay := os.Getenv("THREADS_MAX_DELAY"); maxDelay != "" {
		if delay, err := time.ParseDuration(maxDelay); err == nil {
			config.RetryConfig.MaxDelay = delay
		}
	}

	if backoffFactor := os.Getenv("THREADS_BACKOFF_FACTOR"); backoffFactor != "" {
		if factor, err := strconv.ParseFloat(backoffFactor, 64); err == nil && factor > 0 {
			config.RetryConfig.BackoffFactor = factor
		}
	}

	return config, nil
}

// Validate validates the configuration and returns an error if invalid
func (c *Config) Validate() error {
	if c.ClientID == "" {
		return fmt.Errorf("ClientID is required")
	}

	if c.ClientSecret == "" {
		return fmt.Errorf("ClientSecret is required")
	}

	if c.RedirectURI == "" {
		return fmt.Errorf("RedirectURI is required")
	}

	if err := validateRedirectURI(c.RedirectURI); err != nil {
		return err
	}

	if len(c.Scopes) == 0 {
		return fmt.Errorf("at least one scope is required")
	}

	if err := validateScopes(c.Scopes); err != nil {
		return err
	}

	if c.HTTPTimeout <= 0 {
		return fmt.Errorf("HTTPTimeout must be positive")
	}

	if c.MaxResponseBodySize < 0 {
		return fmt.Errorf("MaxResponseBodySize must not be negative")
	}

	if c.ContainerPollTimeout < 0 {
		return fmt.Errorf("ContainerPollTimeout must not be negative")
	}

	// Zero means the default interval, so only a set value is checked
	maxInterval := maxContainerPollInterval
	if c.ContainerPollTimeout > containerPollTimeout {
		maxInterval = maxLongContainerPollInterval
	}
	if c.ContainerPollTimeout > 0 && c.ContainerPollInterval > c.ContainerPollTimeout {
		return fmt.Errorf("ContainerPollInterval must not be longer than ContainerPollTimeout")
	}
	if c.ContainerPollInterval != 0 &&
		(c.ContainerPollInterval < minContainerPollInterval || c.ContainerPollInterval > maxInterval) {
		return fmt.Errorf("ContainerPollInterval must be between %s and %s, or 0 for the default",
			minContainerPollInterval, maxInterval)
	}

	if c.RetryConfig != nil {
		if c.RetryConfig.MaxRetries < 0 {
			return fmt.Errorf("RetryConfig.MaxRetries must be non-negative")
		}

		if c.RetryConfig.InitialDelay <= 0 {
			return fmt.Errorf("RetryConfig.InitialDelay must be positive")
		}

		if c.RetryConfig.MaxDelay <= 0 {
			return fmt.Errorf("RetryConfig.MaxDelay must be positive")
		}

		if c.RetryConfig.BackoffFactor <= 0 {
			return fmt.Errorf("RetryConfig.BackoffFactor must be positive")
		}

		if c.RetryConfig.InitialDelay > c.RetryConfig.MaxDelay {
			return fmt.Errorf("RetryConfig.InitialDelay cannot be greater than MaxDelay")
		}
	}

	if c.BaseURL == "" {
		return fmt.Errorf("BaseURL is required")
	}

	if err := validateBaseURL(c.BaseURL, c.AllowInsecureBaseURL); err != nil {
		return err
	}

	return nil
}

// clone returns a deep copy of the configuration. The client keeps a private
// clone so that defaulting never mutates the caller's Config and so a stored
// config can be treated as immutable by concurrent readers.
func (c *Config) clone() *Config {
	if c == nil {
		return nil
	}
	copied := *c
	copied.Scopes = append([]string(nil), c.Scopes...)
	if c.RetryConfig != nil {
		retryConfigCopy := *c.RetryConfig
		copied.RetryConfig = &retryConfigCopy
	}
	return &copied
}

// SetDefaults sets default values for any unset configuration options
func (c *Config) SetDefaults() {
	if len(c.Scopes) == 0 {
		c.Scopes = []string{"threads_basic", "threads_content_publish", "threads_manage_insights", "threads_manage_replies", "threads_read_replies"}
	}

	if c.HTTPTimeout == 0 {
		c.HTTPTimeout = DefaultHTTPTimeout
	}

	if c.MaxResponseBodySize == 0 {
		c.MaxResponseBodySize = DefaultMaxResponseBodySize
	}

	c.RetryConfig = c.RetryConfig.withDefaults()

	if c.BaseURL == "" {
		c.BaseURL = "https://graph.threads.net"
	}

	if c.UserAgent == "" {
		c.UserAgent = DefaultUserAgent
	}
}

// NewClient creates a new Threads API client with the provided configuration.
// The client is thread-safe and can be used concurrently from multiple goroutines.
func NewClient(config *Config) (*Client, error) {
	if config == nil {
		return nil, fmt.Errorf("config cannot be nil")
	}

	// Default onto a private copy so the caller's Config is never mutated,
	// and so the stored config can be treated as immutable.
	config = config.clone()
	config.SetDefaults()

	// Validate the configuration
	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}

	// Use memory storage as default if none provided
	tokenStorage := config.TokenStorage
	if tokenStorage == nil {
		tokenStorage = &MemoryTokenStorage{}
	}

	// Create rate limiter
	rateLimiterConfig := &RateLimiterConfig{
		InitialLimit:      100, // Default limit, will be updated from API responses
		BackoffMultiplier: 2.0,
		MaxBackoff:        5 * time.Minute,
		QueueSize:         100,
		Logger:            config.Logger,
	}
	rateLimiter := NewRateLimiter(rateLimiterConfig)

	// Create HTTP client
	httpClient := NewHTTPClient(config, rateLimiter)

	client := &Client{
		httpClient:   httpClient,
		rateLimiter:  rateLimiter,
		tokenStorage: tokenStorage,
		refresh:      refreshState{sem: make(chan struct{}, 1)},
	}
	client.state.Store(&clientState{config: config, http: httpClient.configSnapshot()})

	// Try to load existing token from storage
	if tokenInfo, err := tokenStorage.Load(); err == nil && tokenInfo != nil {
		stored := tokenInfo.normalized()
		client.tokenInfo = stored
		client.accessToken = stored.AccessToken
	}

	return client, nil
}

// NewClientFromEnv creates a new Threads API client using environment variables.
// This is a convenience function that combines NewConfigFromEnv and NewClient.
func NewClientFromEnv() (*Client, error) {
	config, err := NewConfigFromEnv()
	if err != nil {
		return nil, fmt.Errorf("failed to create config from environment: %w", err)
	}

	return NewClient(config)
}

// NewClientWithToken creates a new Threads API client with an existing access token.
// The function validates the token by calling the debug_token endpoint.
func NewClientWithToken(accessToken string, config *Config) (*Client, error) {
	if accessToken == "" {
		return nil, fmt.Errorf("access token cannot be empty")
	}

	// Create the client first
	client, err := NewClient(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create client: %w", err)
	}

	// The debug call needs a token. Keep this one out of the token storage, which
	// may hold a good token, until the API has accepted it.
	client.mu.Lock()
	client.accessToken = accessToken
	client.mu.Unlock()

	// Validate and get accurate token information via debug_token. If that
	// endpoint fails (graph.threads.net returns HTTP 500 for valid tokens on
	// dev-mode apps), fall back to a /me call which reliably validates the
	// token and returns the user ID needed to bootstrap TokenInfo.
	debugResp, debugErr := client.DebugToken(context.Background(), accessToken)
	if debugErr == nil {
		if err := client.SetTokenFromDebugInfo(accessToken, debugResp); err != nil {
			return nil, fmt.Errorf("failed to set token info: %w", err)
		}
		return client, nil
	}

	// debug_token failed — verify with /me as fallback. Call httpClient
	// directly rather than TestAPICall (which is test-only infrastructure).
	meResp, meErr := client.httpClient.GETContext(context.Background(), "/v1.0/me", url.Values{"fields": {"id"}}, accessToken)
	if meErr != nil {
		return nil, fmt.Errorf("failed to validate token (debug_token: %v, /me: %w)", debugErr, meErr)
	}

	var me struct {
		ID string `json:"id"`
	}
	if jsonErr := json.Unmarshal(meResp.Body, &me); jsonErr != nil {
		return nil, fmt.Errorf("failed to parse /me response (debug_token also failed: %v): %w", debugErr, jsonErr)
	}
	if me.ID == "" {
		return nil, fmt.Errorf("failed to validate token: %w", debugErr)
	}

	// /me succeeded — token is valid. Set token info with the user ID and a
	// 60-day expiry (standard Threads long-lived token lifetime).
	if err := client.SetTokenInfo(&TokenInfo{
		AccessToken: accessToken,
		TokenType:   TokenTypeBearer,
		ExpiresAt:   time.Now().Add(longLivedTokenLifetime),
		UserID:      me.ID,
		CreatedAt:   time.Now(),
	}); err != nil {
		return nil, fmt.Errorf("failed to set token info: %w", err)
	}

	return client, nil
}

// SetTokenInfo sets the token information in a thread-safe manner
func (c *Client) SetTokenInfo(tokenInfo *TokenInfo) error {
	if tokenInfo == nil {
		return fmt.Errorf("tokenInfo cannot be nil")
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	return c.setTokenLocked(tokenInfo)
}

// setTokenLocked is SetTokenInfo for callers that hold c.mu.
func (c *Client) setTokenLocked(tokenInfo *TokenInfo) error {
	stored := tokenInfo.normalized()

	c.tokenInfo = stored
	c.accessToken = stored.AccessToken

	// Store the token using the configured storage
	if err := c.tokenStorage.Store(stored); err != nil {
		return fmt.Errorf("failed to store token: %w", err)
	}

	return nil
}

// GetTokenInfo returns the current token information in a thread-safe manner
func (c *Client) GetTokenInfo() *TokenInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.tokenInfo == nil {
		return nil
	}

	// Return a copy to prevent external modification
	tokenCopy := *c.tokenInfo
	return &tokenCopy
}

// IsAuthenticated returns true if the client has a valid access token
func (c *Client) IsAuthenticated() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.accessToken != "" && c.tokenInfo != nil
}

// IsTokenExpired returns true if the current token is expired
func (c *Client) IsTokenExpired() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.tokenInfo.expiresWithin(0)
}

// IsTokenExpiringSoon returns true if the token expires within the given duration
func (c *Client) IsTokenExpiringSoon(within time.Duration) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.tokenInfo.expiresWithin(within)
}

// ValidateToken validates the current token by making a test API call
func (c *Client) ValidateToken() error {
	if !c.IsAuthenticated() {
		return NewAuthenticationError(401, "No token available", "Client is not authenticated")
	}

	if c.IsTokenExpired() {
		return NewAuthenticationError(401, "Token expired", "The access token has expired")
	}

	// Make a simple API call to validate the token
	_, err := c.TestAPICall("GET", "/v1.0/me", map[string]string{
		"fields": "id",
	})

	return err
}

// EnsureValidToken ensures the client has a valid, non-expired token.
// It tries to refresh a token that is expired or expires within an hour. A
// failed refresh is an error only when the token has expired: short-lived
// tokens cannot be refreshed, and work until they expire.
//
// The refresh of a token that still works can finish in the background, after
// this method has returned. A program that exits soon after its requests should
// call RefreshToken itself.
func (c *Client) EnsureValidToken(ctx context.Context) error {
	if !c.IsAuthenticated() {
		return NewAuthenticationError(401, "No token available", "Client is not authenticated")
	}

	if !c.IsTokenExpiringSoon(tokenRefreshWindow) {
		return nil
	}

	if ctx == nil {
		ctx = context.Background()
	}

	// One refresh runs at a time. The other callers wait for it only if their
	// token no longer works.
	waitingSince := time.Now()
	select {
	case c.refresh.sem <- struct{}{}:
	default:
		if !c.IsTokenExpired() {
			return nil
		}
		select {
		case c.refresh.sem <- struct{}{}:
		case <-ctx.Done():
			return fmt.Errorf("failed to refresh token: %w", ctx.Err())
		}
	}

	token := c.currentToken()
	if token.AccessToken != "" && !token.expiresWithin(0) {
		return c.refreshInTime(ctx, token)
	}
	defer func() { <-c.refresh.sem }()

	if c.refresh.failedFor == token.AccessToken && c.refresh.failedAt.After(waitingSince) {
		return c.refresh.err // Failed while waiting
	}
	err := c.RefreshToken(ctx)
	if err == nil {
		return c.requireToken()
	}
	err = fmt.Errorf("failed to refresh token: %w", err)
	if !contextDone(ctx) {
		c.refresh.failed(token, err)
	}
	return err
}

// refreshInTime refreshes a token that still works, if it is due. The caller
// holds the refresh slot, which this method releases.
//
// A token that misses its refresh is lost, so the refresh does not depend on the
// caller: it goes on when ctx ends. The caller waits for it no longer than
// tokenRefreshMaxWait or half of the time ctx has left, and then uses the token
// it has.
func (c *Client) refreshInTime(ctx context.Context, token TokenInfo) error {
	recentlyFailed := c.refresh.failedFor == token.AccessToken && time.Since(c.refresh.failedAt) < c.refresh.retryAfter
	if recentlyFailed || !token.expiresWithin(tokenRefreshWindow) {
		<-c.refresh.sem
		return nil
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { <-c.refresh.sem }()

		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tokenRefreshTimeout)
		defer cancel()
		err := c.refreshRecovered(refreshCtx)
		if err == nil {
			return
		}
		c.refresh.failed(token, fmt.Errorf("failed to refresh token: %w", err))
		if logger := c.getConfig().Logger; logger != nil {
			logger.Warn("Could not refresh the token, using it until it expires",
				"expires_at", token.ExpiresAt, "error", err.Error())
		}
	}()

	wait := tokenRefreshMaxWait
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline)/2 < wait {
		wait = time.Until(deadline) / 2
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	case <-ctx.Done():
		return fmt.Errorf("failed to refresh token: %w", ctx.Err())
	}
	if c.IsAuthenticated() && c.IsTokenExpired() {
		return c.EnsureValidToken(ctx) // Expired meanwhile, so wait for a new one
	}
	return c.requireToken()
}

// refreshRecovered is RefreshToken for a goroutine of the library. A panic of the
// caller's TokenStorage, Logger or transport, which nothing else could recover
// there, becomes an error.
func (c *Client) refreshRecovered(ctx context.Context) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return c.RefreshToken(ctx)
}

// requireToken returns an error if the token was cleared during its refresh.
func (c *Client) requireToken() error {
	if !c.IsAuthenticated() {
		return NewAuthenticationError(401, "No token available", "The token was cleared during its refresh")
	}
	return nil
}

// failed remembers a failed refresh of token, for half of the time the token has
// left at most, so that there is always another attempt.
func (r *refreshState) failed(token TokenInfo, err error) {
	r.failedFor, r.failedAt, r.err = token.AccessToken, time.Now(), err
	r.retryAfter = tokenRefreshFailedDelay
	status := httpStatusOf(err)
	if IsAuthenticationError(err) || (status >= 400 && status < 500 && !IsRateLimitError(err) && !IsTransientError(err)) {
		r.retryAfter = tokenRefreshRefusedDelay
	}
	if left := time.Until(token.ExpiresAt); r.retryAfter > left/2 {
		r.retryAfter = left / 2
	}
}

// ClearToken removes the current token from the client and storage
func (c *Client) ClearToken() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.accessToken = ""
	c.tokenInfo = nil

	// Clear from storage
	if err := c.tokenStorage.Delete(); err != nil {
		return fmt.Errorf("failed to clear token from storage: %w", err)
	}

	return nil
}

// GetConfig returns a copy of the client configuration
func (c *Client) GetConfig() *Config {
	// Return a copy to prevent external modification
	return c.getConfig().clone()
}

// UpdateConfig updates the client configuration with validation. Future HTTP
// requests use the new transport settings; requests already in flight retain
// the configuration snapshot with which they started. TokenStorage is the
// exception: the client keeps the one it was created with.
func (c *Client) UpdateConfig(newConfig *Config) error {
	if newConfig == nil {
		return fmt.Errorf("config cannot be nil")
	}

	// Default onto a private copy before validation, matching NewClient: the
	// caller's Config is left untouched even when validation fails.
	effective := newConfig.clone()
	effective.SetDefaults()

	// Validate the new configuration
	if err := effective.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.httpClient.updateConfig(effective)
	c.state.Store(&clientState{config: effective, http: c.httpClient.configSnapshot()})

	return nil
}

// Clone creates a new client instance with the same configuration and its own
// state. Tokens in the default memory storage are not copied; a configured
// TokenStorage is shared by both clients.
func (c *Client) Clone() (*Client, error) {
	config := c.GetConfig()
	return NewClient(config)
}

// CloneWithConfig creates a new client instance with a different configuration
func (c *Client) CloneWithConfig(newConfig *Config) (*Client, error) {
	return NewClient(newConfig)
}

// safeJSONUnmarshal safely unmarshal's JSON with proper error handling for empty responses
func safeJSONUnmarshal(data []byte, v any, context string, requestID string) error {
	// Check for empty response
	if len(data) == 0 {
		return NewAPIError(200, "Empty response", fmt.Sprintf("Received empty response for %s", context), requestID)
	}

	// Check for whitespace-only response
	trimmed := strings.TrimSpace(string(data))
	if len(trimmed) == 0 {
		return NewAPIError(200, "Empty response", fmt.Sprintf("Received whitespace-only response for %s", context), requestID)
	}

	// Check for non-JSON response (common error responses)
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return NewAPIError(200, "Invalid JSON response", fmt.Sprintf("Received non-JSON response for %s: %s", context, string(data)), requestID)
	}

	// Attempt to unmarshal
	if err := json.Unmarshal(data, v); err != nil {
		return NewAPIError(200, "Failed to parse JSON response", fmt.Sprintf("JSON parsing failed for %s: %s", context, err.Error()), requestID)
	}

	return nil
}

// GetRateLimitStatus returns the current rate limit status. If rate limiting
// has been disabled via DisableRateLimiting, returns a zero RateLimitStatus.
func (c *Client) GetRateLimitStatus() RateLimitStatus {
	c.mu.RLock()
	rl := c.rateLimiter
	c.mu.RUnlock()
	if rl == nil {
		return RateLimitStatus{}
	}
	return rl.GetStatus()
}

// IsNearRateLimit returns true if the client is close to hitting rate limits.
// Returns false if rate limiting has been disabled.
func (c *Client) IsNearRateLimit(threshold float64) bool {
	c.mu.RLock()
	rl := c.rateLimiter
	c.mu.RUnlock()
	if rl == nil {
		return false
	}
	return rl.IsNearLimit(threshold)
}

// IsRateLimited returns true if the client is currently rate limited by the
// API. Returns false if rate limiting has been disabled.
func (c *Client) IsRateLimited() bool {
	c.mu.RLock()
	rl := c.rateLimiter
	c.mu.RUnlock()
	if rl == nil {
		return false
	}
	return rl.IsRateLimited()
}

// DisableRateLimiting disables the rate limiter entirely.
// Use with caution — this will allow unlimited requests to the API.
// The change is propagated to the underlying HTTPClient so it takes effect
// on the request path (HTTPClient holds its own rate-limiter reference).
func (c *Client) DisableRateLimiting() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rateLimiter = nil
	if c.httpClient != nil {
		c.httpClient.setRateLimiter(nil)
	}
}

// EnableRateLimiting re-enables rate limiting with a new rate limiter and
// installs it on the underlying HTTPClient.
func (c *Client) EnableRateLimiting() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rateLimiter == nil {
		rateLimiterConfig := &RateLimiterConfig{
			InitialLimit:      100,
			BackoffMultiplier: 2.0,
			MaxBackoff:        5 * time.Minute,
			QueueSize:         100,
			Logger:            c.getConfig().Logger,
		}
		c.rateLimiter = NewRateLimiter(rateLimiterConfig)
	}
	if c.httpClient != nil {
		c.httpClient.setRateLimiter(c.rateLimiter)
	}
}

// WaitForRateLimit blocks until it's safe to make another request. If rate
// limiting has been disabled, returns immediately.
func (c *Client) WaitForRateLimit(ctx context.Context) error {
	c.mu.RLock()
	rl := c.rateLimiter
	c.mu.RUnlock()
	if rl == nil {
		return nil
	}
	return rl.Wait(ctx)
}

// TestAPICall makes a test API call (for testing purposes only)
func (c *Client) TestAPICall(method, path string, params map[string]string) (*Response, error) {
	c.mu.RLock()
	token := c.accessToken
	c.mu.RUnlock()

	queryParams := url.Values{}
	for key, value := range params {
		queryParams.Set(key, value)
	}

	switch method {
	case "GET":
		return c.httpClient.GETContext(context.Background(), path, queryParams, token)
	case "POST":
		return c.httpClient.POSTContext(context.Background(), path, queryParams, token)
	default:
		return c.httpClient.GETContext(context.Background(), path, queryParams, token)
	}
}

// Compile-time check to ensure Client implements ClientInterface
var _ ClientInterface = (*Client)(nil)
