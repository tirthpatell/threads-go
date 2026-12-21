package threads

import (
	"context"
	"fmt"
	"net/url"
)

// buildRepliesParams builds query parameters for replies and conversation requests
func buildRepliesParams(opts *RepliesOptions, maxLimit int, limitDescription string) (url.Values, error) {
	params := url.Values{"fields": {ReplyFields}}
	if opts == nil {
		return params, nil
	}

	if opts.Limit > maxLimit {
		return nil, NewValidationError(400, "Limit too large", fmt.Sprintf("Maximum limit is %d %s", maxLimit, limitDescription), "limit")
	}
	params.Set("fields", fieldsOr(opts.Fields, ReplyFields))
	setPaging(params, opts.Limit, opts.Before, opts.After)
	if opts.Reverse != nil {
		params.Set("reverse", fmt.Sprintf("%t", *opts.Reverse))
	}
	return params, nil
}

// fetchRepliesData retrieves one page of replies. dataType names it in errors.
func (c *Client) fetchRepliesData(ctx context.Context, path string, params url.Values, dataType string) (*RepliesResponse, error) {
	var replies RepliesResponse
	if err := c.getJSON(ctx, path, params, &replies, dataType); err != nil {
		return nil, err
	}
	return &replies, nil
}

// GetReplies retrieves replies to a specific post with pagination support
func (c *Client) GetReplies(ctx context.Context, postID PostID, opts *RepliesOptions) (*RepliesResponse, error) {
	if !postID.Valid() {
		return nil, NewValidationError(400, ErrEmptyPostID, "Cannot retrieve replies without post ID", "post_id")
	}
	params, err := buildRepliesParams(opts, MaxPostsPerRequest, "replies per request")
	if err != nil {
		return nil, err
	}
	return c.fetchRepliesData(ctx, fmt.Sprintf("/%s/replies", postID), params, "post replies")
}

// GetConversation retrieves a flattened conversation thread for a specific post
func (c *Client) GetConversation(ctx context.Context, postID PostID, opts *RepliesOptions) (*RepliesResponse, error) {
	if !postID.Valid() {
		return nil, NewValidationError(400, ErrEmptyPostID, "Cannot retrieve conversation without post ID", "post_id")
	}
	params, err := buildRepliesParams(opts, MaxPostsPerRequest, "posts per request")
	if err != nil {
		return nil, err
	}
	return c.fetchRepliesData(ctx, fmt.Sprintf("/%s/conversation", postID), params, "conversation")
}

// GetPendingReplies retrieves pending replies for a post with reply approvals enabled
func (c *Client) GetPendingReplies(ctx context.Context, postID PostID, opts *PendingRepliesOptions) (*RepliesResponse, error) {
	if !postID.Valid() {
		return nil, NewValidationError(400, ErrEmptyPostID, "Cannot retrieve pending replies without post ID", "post_id")
	}

	if opts == nil {
		opts = &PendingRepliesOptions{}
	}

	params, err := buildRepliesParams(&RepliesOptions{
		Limit:   opts.Limit,
		Before:  opts.Before,
		After:   opts.After,
		Reverse: opts.Reverse,
		Fields:  opts.Fields,
	}, MaxPostsPerRequest, "pending replies per request")
	if err != nil {
		return nil, err
	}
	switch opts.ApprovalStatus {
	case "":
	case ApprovalStatusPending, ApprovalStatusIgnored:
		params.Set("approval_status", string(opts.ApprovalStatus))
	default:
		return nil, NewValidationError(400, "Invalid approval status", "Approval status must be 'pending' or 'ignored'", "approval_status")
	}
	return c.fetchRepliesData(ctx, fmt.Sprintf("/%s/pending_replies", postID), params, "pending replies")
}

// ApprovePendingReply approves a pending reply, making it publicly visible
func (c *Client) ApprovePendingReply(ctx context.Context, replyID PostID) error {
	return c.manageReply(ctx, replyID, "manage_pending_reply", "approve", true, "approve")
}

// IgnorePendingReply ignores a pending reply (it can still be approved later)
func (c *Client) IgnorePendingReply(ctx context.Context, replyID PostID) error {
	return c.manageReply(ctx, replyID, "manage_pending_reply", "approve", false, "ignore")
}

// HideReply hides a specific reply for moderation purposes
func (c *Client) HideReply(ctx context.Context, replyID PostID) error {
	return c.manageReply(ctx, replyID, "manage_reply", "hide", true, "hide")
}

// UnhideReply unhides a specific reply that was previously hidden
func (c *Client) UnhideReply(ctx context.Context, replyID PostID) error {
	return c.manageReply(ctx, replyID, "manage_reply", "hide", false, "unhide")
}

// manageReply sets param to value on an edge of a reply. action is the verb
// for errors and logs.
func (c *Client) manageReply(ctx context.Context, replyID PostID, edge, param string, value bool, action string) error {
	if !replyID.Valid() {
		return NewValidationError(400, "Reply ID is required", fmt.Sprintf("Cannot %s reply without ID", action), "reply_id")
	}
	params := url.Values{param: {fmt.Sprintf("%t", value)}}
	return c.postAction(ctx, fmt.Sprintf("/%s/%s", replyID, edge), params, fmt.Sprintf("%s reply %s", action, replyID))
}
