package threads

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// GetTrendingTopics retrieves the topics trending on Threads in a country.
// countryCode is a two-letter country code such as "US"; Meta's documentation
// lists the countries with trending topics. The request is made with the app
// access token, so no user needs to be signed in.
func (c *Client) GetTrendingTopics(ctx context.Context, countryCode string) (*TrendingTopicsResponse, error) {
	countryCode = strings.ToUpper(strings.TrimSpace(countryCode))
	if !validCountryCode(countryCode) {
		return nil, NewValidationError(400, "Invalid country code", "Country code must be two letters, for example US", "country_code")
	}

	params := url.Values{
		"country_code": {countryCode},
	}

	resp, err := c.getWithAppToken(ctx, "/trending_topics", params)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != 200 {
		return nil, c.handleAPIError(resp)
	}

	var topicsResp TrendingTopicsResponse
	if err := safeJSONUnmarshal(resp.Body, &topicsResp, "trending topics response", resp.RequestID); err != nil {
		return nil, err
	}

	return &topicsResp, nil
}

// GetTrendingTopicPosts retrieves the top or recent posts of a trending topic.
// trendID comes from GetTrendingTopics. The app needs advanced access to the
// Threads Trending Topics feature. The request is made with the app access token.
func (c *Client) GetTrendingTopicPosts(ctx context.Context, trendID TrendID, opts *TrendingPostsOptions) (*PostsResponse, error) {
	if !trendID.Valid() {
		return nil, NewValidationError(400, ErrEmptyTrendID, "Cannot retrieve posts without a trend ID", "trend_id")
	}

	params := url.Values{
		"fields": {TrendingPostFields},
	}

	if opts != nil {
		if len(opts.Fields) > 0 {
			params.Set("fields", strings.Join(opts.Fields, ","))
		}
		if opts.PostType != "" {
			params.Set("trending_post_type", string(opts.PostType))
		}
		if opts.Limit > 0 {
			params.Set("limit", fmt.Sprintf("%d", opts.Limit))
		}
		if opts.Before != "" {
			params.Set("before", opts.Before)
		}
		if opts.After != "" {
			params.Set("after", opts.After)
		}
	}

	path := fmt.Sprintf("/%s/posts", trendID.String())
	resp, err := c.getWithAppToken(ctx, path, params)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != 200 {
		return nil, c.handleAPIError(resp)
	}

	var postsResp PostsResponse
	if err := safeJSONUnmarshal(resp.Body, &postsResp, "trending topic posts response", resp.RequestID); err != nil {
		return nil, err
	}

	return &postsResp, nil
}

// getWithAppToken performs a GET request authenticated with the app access
// token. The token goes in the Authorization header so the app secret stays
// out of the request URL.
func (c *Client) getWithAppToken(ctx context.Context, path string, params url.Values) (*Response, error) {
	st := c.getState()
	appToken := appAccessTokenShorthand(st.config)
	if appToken == "" {
		return nil, NewAuthenticationError(401, "No app access token available", "ClientID and ClientSecret must be configured")
	}

	return c.httpClient.GETWithConfig(ctx, path, params, appToken, st.http)
}

// validCountryCode reports whether s is two upper-case ASCII letters.
func validCountryCode(s string) bool {
	if len(s) != 2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}
