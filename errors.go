package threads

import (
	"errors"
	"fmt"
	"time"
)

// ErrResponseTooLarge is returned when an HTTP response exceeds the configured
// maximum response body size.
var ErrResponseTooLarge = errors.New("response body exceeds configured maximum")

// BaseError represents a base error type for all Threads API errors.
// For error handling patterns, see: https://developers.facebook.com/documentation/threads/troubleshooting
type BaseError struct {
	Code           int    `json:"code"`
	Message        string `json:"message"`
	Type           string `json:"type"`
	Details        string `json:"details,omitempty"`
	IsTransient    bool   `json:"is_transient,omitempty"`
	HTTPStatusCode int    `json:"http_status_code,omitempty"`
	ErrorSubcode   int    `json:"error_subcode,omitempty"`
	// UserTitle and UserMessage are Meta's explanation for the end user. Most
	// errors have none.
	UserTitle   string `json:"user_title,omitempty"`
	UserMessage string `json:"user_message,omitempty"`
}

// Error implements the error interface
func (e *BaseError) Error() string {
	if e.Details != "" {
		return fmt.Sprintf("threads api error %d (%s): %s - %s", e.Code, e.Type, e.Message, e.Details)
	}
	return fmt.Sprintf("threads api error %d (%s): %s", e.Code, e.Type, e.Message)
}

// AuthenticationError represents authentication-related errors such as
// invalid tokens, expired tokens, or missing authentication credentials.
// Common HTTP status codes: 401 (Unauthorized), 403 (Forbidden).
type AuthenticationError struct {
	*BaseError
}

// NewAuthenticationError creates a new authentication error with the specified details.
// Use this when authentication fails, tokens are invalid/expired, or credentials are missing.
// The code parameter should typically be 401 or 403.
func NewAuthenticationError(code int, message, details string) *AuthenticationError {
	return &AuthenticationError{
		BaseError: &BaseError{
			Code:    code,
			Message: message,
			Type:    "authentication_error",
			Details: details,
		},
	}
}

// RateLimitError represents rate limiting errors when API quota is exceeded.
// Contains RetryAfter duration indicating when the client can retry the request.
// Common HTTP status code: 429 (Too Many Requests).
type RateLimitError struct {
	*BaseError
	RetryAfter time.Duration `json:"retry_after"`
}

// NewRateLimitError creates a new rate limit error with retry information.
// The retryAfter parameter indicates how long to wait before retrying.
// The code parameter should typically be 429.
func NewRateLimitError(code int, message, details string, retryAfter time.Duration) *RateLimitError {
	return &RateLimitError{
		BaseError: &BaseError{
			Code:    code,
			Message: message,
			Type:    "rate_limit_error",
			Details: details,
		},
		RetryAfter: retryAfter,
	}
}

// ValidationError represents validation-related errors such as invalid parameters,
// missing required fields, or data that doesn't meet API requirements.
// The Field property indicates which field failed validation.
// Common HTTP status code: 400 (Bad Request).
type ValidationError struct {
	*BaseError
	Field string `json:"field,omitempty"`
}

// NewValidationError creates a new validation error with field information.
// The field parameter should indicate which input field failed validation.
// The code parameter should typically be 400.
func NewValidationError(code int, message, details, field string) *ValidationError {
	return &ValidationError{
		BaseError: &BaseError{
			Code:    code,
			Message: message,
			Type:    "validation_error",
			Details: details,
		},
		Field: field,
	}
}

// NetworkError represents network-related errors such as connection failures,
// timeouts, or DNS resolution issues. The Temporary field indicates if the
// error is likely transient and the request can be retried.
type NetworkError struct {
	*BaseError
	Temporary bool  `json:"temporary"`
	Cause     error `json:"-"`
}

// Unwrap returns the underlying error, enabling errors.Is/errors.As
// to inspect the original cause (e.g., context.Canceled).
func (e *NetworkError) Unwrap() error {
	return e.Cause
}

// NewNetworkError creates a new network error with temporary status.
// Set temporary to true for transient errors that may succeed on retry.
// The code may be 0 for client-side network failures.
func NewNetworkError(code int, message, details string, temporary bool) *NetworkError {
	return NewNetworkErrorWithCause(code, message, details, temporary, nil)
}

// NewNetworkErrorWithCause creates a new network error that wraps an underlying cause.
// The cause is accessible via Unwrap(), enabling errors.Is/errors.As on the original error.
func NewNetworkErrorWithCause(code int, message, details string, temporary bool, cause error) *NetworkError {
	return &NetworkError{
		BaseError: &BaseError{
			Code:    code,
			Message: message,
			Type:    "network_error",
			Details: details,
		},
		Temporary: temporary,
		Cause:     cause,
	}
}

// APIError represents general server-side API errors not covered by other error types.
// The RequestID can be used for debugging with Threads API support.
// Common HTTP status codes: 500 (Internal Server Error), 503 (Service Unavailable).
type APIError struct {
	*BaseError
	RequestID string `json:"request_id,omitempty"`
}

// NewAPIError creates a new API error with optional request ID.
// The requestID parameter helps with debugging and should be included when available
// from API response headers.
func NewAPIError(code int, message, details, requestID string) *APIError {
	return &APIError{
		BaseError: &BaseError{
			Code:    code,
			Message: message,
			Type:    "api_error",
			Details: details,
		},
		RequestID: requestID,
	}
}

// ContainerError reports a media container that Threads will not publish,
// because processing failed (status ERROR) or the container expired (status
// EXPIRED). Retrying the publish of the same container cannot succeed.
type ContainerError struct {
	ContainerID string `json:"container_id"`
	Status      string `json:"status"`
	Message     string `json:"message,omitempty"`
}

// Error implements the error interface
func (e *ContainerError) Error() string {
	switch {
	case e.Status == ContainerStatusExpired:
		return "container expired before it could be published"
	case e.Message != "":
		return "container processing failed: " + e.Message
	default:
		return "container processing failed with error status"
	}
}

// IsContainerError checks if an error is a container error.
// Returns true if the error is of type *ContainerError.
func IsContainerError(err error) bool {
	var containerError *ContainerError
	return errors.As(err, &containerError)
}

// PublishError reports that publishing a container failed or was interrupted.
// The post can still be live, for example after a timeout. To try again, call
// PublishContainer with ContainerID instead of creating the post anew: it
// returns the post if there already is one.
type PublishError struct {
	ContainerID string
	Cause       error

	message string
}

// Error implements the error interface
func (e *PublishError) Error() string {
	return fmt.Sprintf("%s (container %s): %v", e.message, e.ContainerID, e.Cause)
}

// Unwrap returns the reason of the failure.
func (e *PublishError) Unwrap() error {
	return e.Cause
}

// PostFetchError reports that a post was published but could not be read back.
// The post is live: publishing the same content again creates a duplicate. Use
// PostID to fetch it later. Config.SkipPostFetch avoids the read entirely.
//
// IsAuthenticationError, IsRateLimitError, IsNetworkError and IsTransientError
// are false for this error, so that they do not suggest repeating the call.
// errors.As finds the cause.
type PostFetchError struct {
	// PostID is the published post. It is empty in the rare case that the API
	// confirms the publishing of ContainerID but does not tell the post's ID.
	PostID      string
	ContainerID string // Empty for posts published without a container
	Cause       error
	// ShareToInstagramStatus is the same as in Post.
	ShareToInstagramStatus string
}

// Error implements the error interface
func (e *PostFetchError) Error() string {
	if e.PostID == "" {
		return fmt.Sprintf("container %s was published, but its post could not be identified: %v", e.ContainerID, e.Cause)
	}
	return fmt.Sprintf("post %s was published but could not be fetched: %v", e.PostID, e.Cause)
}

// Unwrap returns the error of the failed fetch.
func (e *PostFetchError) Unwrap() error {
	return e.Cause
}

// isPostFetchError reports whether err is about a post that is live. The
// helpers that callers use to decide on a retry are false for such an error,
// whatever its cause: repeating the call would publish a second post.
func isPostFetchError(err error) bool {
	var postFetchErr *PostFetchError
	return errors.As(err, &postFetchErr)
}

// ContainerTimeoutError reports that a container was still being processed when
// the wait before publishing ended. The container stays valid for 24 hours:
// check it with GetContainerStatus and publish it with PublishContainer. If it is
// a carousel item, call CreateCarouselPost again instead.
type ContainerTimeoutError struct {
	ContainerID string
	Attempts    int
}

// Error implements the error interface
func (e *ContainerTimeoutError) Error() string {
	return fmt.Sprintf("timeout waiting for container to be ready after %d attempts", e.Attempts)
}

// extractBaseError returns the BaseError of the outermost typed error in err's
// chain, or nil if there is none.
func extractBaseError(err error) *BaseError {
	for ; err != nil; err = errors.Unwrap(err) {
		switch e := err.(type) {
		case *AuthenticationError:
			return e.BaseError
		case *RateLimitError:
			return e.BaseError
		case *ValidationError:
			return e.BaseError
		case *NetworkError:
			return e.BaseError
		case *APIError:
			return e.BaseError
		}
	}
	return nil
}

// httpStatusOf returns the HTTP status of the API's answer behind err, or 0.
func httpStatusOf(err error) int {
	for ; err != nil; err = errors.Unwrap(err) {
		if base := extractBaseError(err); base != nil && base.HTTPStatusCode != 0 {
			return base.HTTPStatusCode
		}
	}
	return 0
}

// setErrorMetadata sets transient flag, HTTP status code, and error subcode on any typed error.
func setErrorMetadata(err error, isTransient bool, httpStatusCode, errorSubcode int) {
	if base := extractBaseError(err); base != nil {
		base.IsTransient = isTransient
		base.HTTPStatusCode = httpStatusCode
		base.ErrorSubcode = errorSubcode
	}
}

// IsAuthenticationError checks if an error is an authentication error.
// This is useful for implementing retry logic or handling authentication failures.
// Returns true if the error is of type *AuthenticationError.
func IsAuthenticationError(err error) bool {
	var authenticationError *AuthenticationError
	return errors.As(err, &authenticationError) && !isPostFetchError(err)
}

// IsRateLimitError checks if an error is a rate limit error.
// Use this to implement backoff strategies when rate limited.
// Returns true if the error is of type *RateLimitError.
func IsRateLimitError(err error) bool {
	var rateLimitError *RateLimitError
	return errors.As(err, &rateLimitError) && !isPostFetchError(err)
}

// IsValidationError checks if an error is a validation error.
// This helps identify client-side input errors that need correction.
// Returns true if the error is of type *ValidationError.
func IsValidationError(err error) bool {
	var validationError *ValidationError
	ok := errors.As(err, &validationError)
	return ok
}

// IsNetworkError checks if an error is a network error.
// Network errors may be temporary and can often be retried.
// Returns true if the error is of type *NetworkError.
func IsNetworkError(err error) bool {
	var networkError *NetworkError
	return errors.As(err, &networkError) && !isPostFetchError(err)
}

// IsAPIError checks if an error is a general API error.
// These are typically server-side issues that may require support.
// Returns true if the error is of type *APIError.
func IsAPIError(err error) bool {
	var APIError *APIError
	ok := errors.As(err, &APIError)
	return ok
}

// IsTransientError checks if an error is marked as transient by the API.
// Transient errors are temporary and the request can be retried.
// Uses errors.As to support wrapped errors, consistent with other IsXxx helpers.
func IsTransientError(err error) bool {
	if isPostFetchError(err) {
		return false
	}
	var authErr *AuthenticationError
	if errors.As(err, &authErr) {
		return authErr.IsTransient
	}
	var rateLimitErr *RateLimitError
	if errors.As(err, &rateLimitErr) {
		return rateLimitErr.IsTransient
	}
	var validationErr *ValidationError
	if errors.As(err, &validationErr) {
		return validationErr.IsTransient
	}
	var networkErr *NetworkError
	if errors.As(err, &networkErr) {
		return networkErr.IsTransient
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.IsTransient
	}
	return false
}
