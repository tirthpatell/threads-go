package threads

import (
	"context"
	"net/url"
	"strings"
)

// KeywordSearch searches for public Threads media by keyword
func (c *Client) KeywordSearch(ctx context.Context, query string, opts *SearchOptions) (*PostsResponse, error) {
	if strings.TrimSpace(query) == "" {
		return nil, NewValidationError(400, ErrEmptySearchQuery, "Cannot search without a query string", "query")
	}

	// Build query parameters according to API documentation
	params := url.Values{
		"q":      {query},
		"fields": {PostExtendedFields}, // Use PostExtendedFields for comprehensive search results
	}

	// Add search options if provided
	if opts != nil {
		if opts.SearchType != "" {
			params.Set("search_type", string(opts.SearchType))
		}
		if opts.SearchMode != "" {
			params.Set("search_mode", string(opts.SearchMode))
		}
		if opts.MediaType != "" {
			// Validate media type
			mediaType := strings.ToUpper(opts.MediaType)
			if mediaType != MediaTypeText && mediaType != MediaTypeImage && mediaType != MediaTypeVideo {
				return nil, NewValidationError(400, "Invalid media type", "Media type must be TEXT, IMAGE, or VIDEO", "media_type")
			}
			params.Set("media_type", mediaType)
		}
		if opts.AuthorUsername != "" {
			// Strip leading @ if present for convenience
			username := strings.TrimPrefix(strings.TrimSpace(opts.AuthorUsername), "@")
			if username == "" {
				return nil, NewValidationError(400, "Invalid author username", "Author username cannot be empty", "author_username")
			}
			params.Set("author_username", username)
		}
		if err := NewValidator().ValidateSearchOptions(opts); err != nil {
			return nil, err
		}
		setPaging(params, opts.Limit, opts.Before, opts.After)
		setTimeRange(params, opts.Since, opts.Until)
		params.Set("fields", fieldsOr(opts.Fields, PostExtendedFields))
	}

	var posts PostsResponse
	if err := c.getJSON(ctx, "/keyword_search", params, &posts, "keyword search response"); err != nil {
		return nil, err
	}
	return &posts, nil
}
