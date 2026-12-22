package threads

import (
	"context"
	"fmt"
	"net/url"
)

// GetPost retrieves a specific post by ID with all available fields. For posts
// of other users these are the PublicPostFields.
func (c *Client) GetPost(ctx context.Context, postID PostID) (*Post, error) {
	post, err := c.getPostFields(ctx, postID, PostExtendedFields)
	if base := extractBaseError(err); base != nil && base.Code == errCodePermission {
		return c.getPostFields(ctx, postID, PublicPostFields)
	}
	return post, err
}

// GetPostFields retrieves only the given fields of a post, for example "id" and
// "text". While an app is in development mode, the API refuses some of the
// fields that GetPost requests for posts of other users.
func (c *Client) GetPostFields(ctx context.Context, postID PostID, fields []string) (*Post, error) {
	return c.getPostFields(ctx, postID, fieldsOr(fields, PostExtendedFields))
}

func (c *Client) getPostFields(ctx context.Context, postID PostID, fields string) (*Post, error) {
	if !postID.Valid() {
		return nil, NewValidationError(400, ErrEmptyPostID, "Cannot retrieve post without ID", "post_id")
	}

	var post Post
	if err := c.getJSON(ctx, "/"+postID.String(), url.Values{"fields": {fields}}, &post, "post response"); err != nil {
		return nil, err
	}
	return &post, nil
}

// GetUserPosts retrieves posts from a specific user with pagination support
func (c *Client) GetUserPosts(ctx context.Context, userID UserID, opts *PaginationOptions) (*PostsResponse, error) {
	// Convert PaginationOptions to PostsOptions for backward compatibility
	var postsOpts *PostsOptions
	if opts != nil {
		postsOpts = &PostsOptions{
			Limit:  opts.Limit,
			Before: opts.Before,
			After:  opts.After,
		}
	}
	return c.GetUserPostsWithOptions(ctx, userID, postsOpts)
}

// GetUserPostsWithOptions retrieves posts from a specific user with enhanced options
func (c *Client) GetUserPostsWithOptions(ctx context.Context, userID UserID, opts *PostsOptions) (*PostsResponse, error) {
	if !userID.Valid() {
		return nil, NewValidationError(400, ErrEmptyUserID, "Cannot retrieve posts without user ID", "user_id")
	}
	return c.listPosts(ctx, fmt.Sprintf("/%s/threads", userID), url.Values{}, opts, PostExtendedFields, "posts response")
}

// GetUserMentions retrieves posts where the user is mentioned
func (c *Client) GetUserMentions(ctx context.Context, userID UserID, opts *PostsOptions) (*PostsResponse, error) {
	if !userID.Valid() {
		return nil, NewValidationError(400, ErrEmptyUserID, "Cannot retrieve mentions without user ID", "user_id")
	}
	return c.listPosts(ctx, fmt.Sprintf("/%s/mentions", userID), url.Values{}, opts, PublicPostFields, "mentions response")
}

// listPosts retrieves one page of posts. params holds what the endpoint needs
// besides opts; defaultFields is requested when opts names no fields.
func (c *Client) listPosts(ctx context.Context, path string, params url.Values, opts *PostsOptions, defaultFields, what string) (*PostsResponse, error) {
	if err := NewValidator().ValidatePostsOptions(opts); err != nil {
		return nil, err
	}

	params.Set("fields", opts.fields(defaultFields))
	if opts != nil {
		setPaging(params, opts.Limit, opts.Before, opts.After)
		setTimeRange(params, opts.Since, opts.Until)
	}

	var posts PostsResponse
	if err := c.getJSON(ctx, path, params, &posts, what); err != nil {
		return nil, err
	}
	return &posts, nil
}

// GetPublishingLimits retrieves the current API quota usage for the user
func (c *Client) GetPublishingLimits(ctx context.Context) (*PublishingLimits, error) {
	// Ensure we have a valid token
	if err := c.EnsureValidToken(ctx); err != nil {
		return nil, err
	}

	// Get user ID from token info
	userID := c.getUserID()
	if !UserID(userID).Valid() {
		return nil, NewAuthenticationError(401, "Invalid user ID", "Token contains an invalid user ID")
	}

	var limits struct {
		Data []PublishingLimits `json:"data"`
	}
	path := fmt.Sprintf("/%s/threads_publishing_limit", userID)
	if err := c.getJSON(ctx, path, url.Values{"fields": {PublishingLimitFields}}, &limits, "publishing limits response"); err != nil {
		return nil, err
	}

	if len(limits.Data) == 0 {
		return nil, NewAPIError(200, "No publishing limits data returned", "API response missing data", "")
	}
	return &limits.Data[0], nil
}

// GetUserGhostPosts retrieves ghost posts from a specific user.
// Ghost posts are text-only posts that are archived after 24 hours.
func (c *Client) GetUserGhostPosts(ctx context.Context, userID UserID, opts *PaginationOptions) (*PostsResponse, error) {
	if !userID.Valid() {
		return nil, NewValidationError(400, ErrEmptyUserID, "Cannot retrieve ghost posts without user ID", "user_id")
	}

	var postsOpts *PostsOptions
	if opts != nil {
		postsOpts = &PostsOptions{Limit: opts.Limit, Before: opts.Before, After: opts.After}
	}
	return c.listPosts(ctx, fmt.Sprintf("/%s/ghost_posts", userID), url.Values{}, postsOpts, GhostPostFields, "ghost posts response")
}
