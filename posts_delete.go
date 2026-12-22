package threads

import (
	"context"
	"errors"
	"fmt"
)

// DeletePost deletes a specific post by ID with proper validation and confirmation.
// Returns the deleted post ID as reported by the API. If the API response cannot
// be parsed, the returned ID will be an empty string; a non-nil error is only
// returned when the request fails or the API reports that it did not delete the post.
// Note: The API enforces a limit of 100 deletes per 24-hour window. Check
// PublishingLimits.DeleteQuotaUsage via GetPublishingLimits to monitor usage.
// The threads_delete permission scope is required for this endpoint.
func (c *Client) DeletePost(ctx context.Context, postID PostID) (string, error) {
	if !postID.Valid() {
		return "", NewValidationError(400, ErrEmptyPostID, "Cannot delete post without ID", "post_id")
	}

	// Ensure we have a valid token
	if err := c.EnsureValidToken(ctx); err != nil {
		return "", err
	}

	// First, validate that the post exists and is owned by the authenticated user
	if err := c.validatePostOwnership(ctx, postID); err != nil {
		return "", err
	}

	return c.deleteOwnPost(ctx, postID)
}

// deleteOwnPost deletes a post whose ownership has been checked
func (c *Client) deleteOwnPost(ctx context.Context, postID PostID) (string, error) {
	// A confirmation can take longer than the token lasts
	if err := c.EnsureValidToken(ctx); err != nil {
		return "", err
	}

	resp, err := c.httpClient.DELETEContext(ctx, "/"+postID.String(), c.getAccessTokenSafe())
	if err != nil {
		return "", err
	}

	if resp.StatusCode != 200 {
		return "", c.handleAPIError(resp)
	}

	return c.checkSuccess(resp, "delete post "+postID.String())
}

// DeletePostWithConfirmation deletes a post with an additional confirmation step
func (c *Client) DeletePostWithConfirmation(ctx context.Context, postID PostID, confirmationCallback func(post *Post) bool) (string, error) {
	if !postID.Valid() {
		return "", NewValidationError(400, ErrEmptyPostID, "Cannot delete post without ID", "post_id")
	}

	if confirmationCallback == nil {
		return "", NewValidationError(400, "Confirmation callback is required", "Must provide confirmation callback", "confirmation_callback")
	}

	// Get the post first to show details for confirmation
	post, err := c.GetPost(ctx, postID)
	if err != nil {
		return "", err
	}

	// Call confirmation callback
	if !confirmationCallback(post) {
		return "", NewValidationError(400, "Deletion cancelled", "User cancelled the deletion", "confirmation")
	}

	if err := c.checkPostOwnership(ctx, post); err != nil {
		return "", err
	}

	return c.deleteOwnPost(ctx, postID)
}

// validatePostOwnership checks that the post exists and is owned by the
// authenticated user.
func (c *Client) validatePostOwnership(ctx context.Context, postID PostID) error {
	post, err := c.getPostFields(ctx, postID, "id,owner,username")
	if err != nil {
		return err
	}
	return c.checkPostOwnership(ctx, post)
}

// checkPostOwnership checks that post is owned by the authenticated user. Empty
// identifiers on either side fail closed — otherwise two empty strings would
// compare equal and silently authorise deletion.
func (c *Client) checkPostOwnership(ctx context.Context, post *Post) error {
	// The token's own user ID usually settles it without another request
	if post.Owner != nil && post.Owner.ID != "" && post.Owner.ID == c.getUserID() {
		return nil
	}

	// Get authenticated user info
	me, err := c.GetMe(ctx)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return NewAuthenticationError(401, "Cannot verify post ownership", "Failed to get authenticated user information")
	}

	// Prefer owner ID when available — it's the canonical identifier and
	// doesn't collide with username handle changes.
	if post.Owner != nil && post.Owner.ID != "" && me.ID != "" {
		if post.Owner.ID != me.ID {
			return NewAuthenticationError(403, "Cannot delete post", fmt.Sprintf("Post %s is owned by user ID %s, not %s", post.ID, post.Owner.ID, me.ID))
		}
		return nil
	}

	// Fall back to username when owner ID is unavailable.
	if post.Username == "" || me.Username == "" {
		return NewAuthenticationError(403, "Cannot verify post ownership", fmt.Sprintf("Post %s has no comparable owner identifier (post.Owner=%v, post.Username=%q, me.ID=%q, me.Username=%q)", post.ID, post.Owner, post.Username, me.ID, me.Username))
	}
	if post.Username != me.Username {
		return NewAuthenticationError(403, "Cannot delete post", fmt.Sprintf("Post %s belongs to user %s, not %s", post.ID, post.Username, me.Username))
	}

	return nil
}
