package threads

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// GetOEmbed retrieves the embed HTML and metadata of a public Threads post or
// profile. threadsURL is a post permalink, a post share link or a profile URL.
// The endpoint needs no access token, so none is sent.
//
// Meta allows the result to be used only to display the post or profile.
func (c *Client) GetOEmbed(ctx context.Context, threadsURL string, opts *OEmbedOptions) (*OEmbedResponse, error) {
	threadsURL = strings.TrimSpace(threadsURL)
	if threadsURL == "" {
		return nil, NewValidationError(400, "URL is required", "Cannot retrieve embed code without a post or profile URL", "url")
	}

	params := url.Values{
		"url": {threadsURL},
	}

	if opts != nil {
		if opts.MaxWidth != 0 {
			if opts.MaxWidth < MinOEmbedWidth || opts.MaxWidth > MaxOEmbedWidth {
				return nil, NewValidationError(400, "Invalid max width",
					fmt.Sprintf("Max width must be between %d and %d pixels", MinOEmbedWidth, MaxOEmbedWidth), "maxwidth")
			}
			params.Set("maxwidth", fmt.Sprintf("%d", opts.MaxWidth))
		}
		if opts.Theme != "" {
			params.Set("theme", string(opts.Theme))
		}
	}

	resp, err := c.httpClient.GETContext(ctx, "/oembed", params, "")
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != 200 {
		return nil, c.handleAPIError(resp)
	}

	var embedResp OEmbedResponse
	if err := safeJSONUnmarshal(resp.Body, &embedResp, "oEmbed response", resp.RequestID); err != nil {
		return nil, err
	}

	return &embedResp, nil
}
