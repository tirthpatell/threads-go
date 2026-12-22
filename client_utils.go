package threads

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// getJSON sends a GET request with the user's token and decodes the response
// into out. what names the response in errors.
func (c *Client) getJSON(ctx context.Context, path string, params url.Values, out any, what string) error {
	return c.getJSONWithRetries(ctx, path, params, out, what, true)
}

func (c *Client) getJSONWithRetries(ctx context.Context, path string, params url.Values, out any, what string, retries bool) error {
	if err := c.EnsureValidToken(ctx); err != nil {
		return err
	}

	// Read the configuration after the token, or a concurrent UpdateConfig and
	// SetTokenInfo could send a new token to the old host
	token := c.getAccessTokenSafe()
	requestConfig := c.httpClient.configSnapshot()
	if !retries {
		requestConfig = requestConfig.withoutRetries()
	}
	resp, err := c.httpClient.GETWithConfig(ctx, path, params, token, requestConfig)
	if err != nil {
		return err
	}

	if resp.StatusCode != 200 {
		return c.handleAPIError(resp)
	}

	return safeJSONUnmarshal(resp.Body, out, what, resp.RequestID)
}

// postAction sends a POST request with the user's token whose response only
// reports success. action describes it in errors and logs.
func (c *Client) postAction(ctx context.Context, path string, params url.Values, action string) error {
	if err := c.EnsureValidToken(ctx); err != nil {
		return err
	}

	resp, err := c.httpClient.POSTContext(ctx, path, params, c.getAccessTokenSafe())
	if err != nil {
		return err
	}

	if resp.StatusCode != 200 {
		return c.handleAPIError(resp)
	}

	_, err = c.checkSuccess(resp, action)
	return err
}

// checkSuccess returns the deleted_id, if any, of a {"success": bool} response,
// and an error if the API reports that the action failed. A 200 response that
// cannot be read counts as success.
func (c *Client) checkSuccess(resp *Response, action string) (deletedID string, err error) {
	var result struct {
		Success   *bool  `json:"success"`
		DeletedID string `json:"deleted_id"`
	}

	logger := c.getConfig().Logger
	if len(resp.Body) > 0 {
		if err := json.Unmarshal(resp.Body, &result); err != nil && logger != nil {
			logger.Warn("Could not parse the response, but got 200 status", "action", action)
		}
	}

	if result.Success != nil && !*result.Success {
		return "", NewAPIError(resp.StatusCode, "Action failed", "API could not "+action, resp.RequestID)
	}

	if logger != nil {
		logger.Info("Action succeeded", "action", action)
	}
	return result.DeletedID, nil
}

// setPaging adds the pagination parameters that are set.
func setPaging(params url.Values, limit int, before, after string) {
	if limit > 0 {
		params.Set("limit", strconv.Itoa(limit))
	}
	if before != "" {
		params.Set("before", before)
	}
	if after != "" {
		params.Set("after", after)
	}
}

// setTimeRange adds the Unix timestamps that are set.
func setTimeRange(params url.Values, since, until int64) {
	if since > 0 {
		params.Set("since", strconv.FormatInt(since, 10))
	}
	if until > 0 {
		params.Set("until", strconv.FormatInt(until, 10))
	}
}

// getUserID extracts user ID from token info
func (c *Client) getUserID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.tokenInfo != nil && c.tokenInfo.UserID != "" {
		return c.tokenInfo.UserID
	}
	return ""
}

// handleAPIError processes API error responses
func (c *Client) handleAPIError(resp *Response) error {
	var apiErr struct {
		Error struct {
			Message      string `json:"message"`
			Type         string `json:"type"`
			Code         int    `json:"code"`
			IsTransient  bool   `json:"is_transient"`
			ErrorSubcode int    `json:"error_subcode"`
			ErrorData    struct {
				Details string `json:"details"`
			} `json:"error_data"`
		} `json:"error"`
	}

	// Try to parse structured error response
	if len(resp.Body) > 0 {
		if err := json.Unmarshal(resp.Body, &apiErr); err == nil && apiErr.Error.Message != "" {
			message := apiErr.Error.Message
			details := apiErr.Error.ErrorData.Details
			errorCode := apiErr.Error.Code
			isTransient := apiErr.Error.IsTransient
			if errorCode == 0 {
				errorCode = resp.StatusCode
			}

			// Return appropriate error type based on status code
			var resultErr error
			switch resp.StatusCode {
			case 401, 403:
				resultErr = NewAuthenticationError(errorCode, message, details)
			case 429:
				var retryAfter time.Duration
				if resp.RateLimit != nil {
					retryAfter = resp.RateLimit.RetryAfter
				}
				resultErr = NewRateLimitError(errorCode, message, details, retryAfter)
			case 400, 422:
				resultErr = NewValidationError(errorCode, message, details, "")
			default:
				resultErr = NewAPIError(errorCode, message, details, resp.RequestID)
			}

			setErrorMetadata(resultErr, isTransient, resp.StatusCode, apiErr.Error.ErrorSubcode)
			return resultErr
		}
	}

	// Fallback to generic error
	message := fmt.Sprintf("API request failed with status %d", resp.StatusCode)
	fallbackErr := NewAPIError(resp.StatusCode, message, truncateDetails(resp.Body), resp.RequestID)
	setErrorMetadata(fallbackErr, false, resp.StatusCode, 0)
	return fallbackErr
}

// sleepCtx waits for d or returns ctx's error if it's cancelled first.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
