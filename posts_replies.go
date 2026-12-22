package threads

import (
	"context"
	"fmt"
	"strings"
)

// CreateReply creates a text reply to a specific post or reply. To reply with
// media, set ReplyTo in the content of CreateImagePost, CreateVideoPost or
// CreateCarouselPost.
func (c *Client) CreateReply(ctx context.Context, content *PostContent) (*Post, error) {
	if content == nil {
		return nil, NewValidationError(400, "Content cannot be nil", "PostContent is required", "content")
	}

	if strings.TrimSpace(content.ReplyTo) == "" {
		return nil, NewValidationError(400, "Reply target is required", "Must specify reply_to_id", "reply_to")
	}

	// PostContent has no media URL, so the API refuses every other type
	if content.MediaType != "" && content.MediaType != MediaTypeText {
		return nil, NewValidationError(400, "Invalid media type", "CreateReply supports TEXT only; set ReplyTo on a media post instead", "media_type")
	}

	text := &TextPostContent{Text: content.Text, ReplyTo: content.ReplyTo}
	if err := c.ValidateTextPostContent(text); err != nil {
		return nil, err
	}
	if strings.TrimSpace(text.Text) == "" {
		return nil, NewValidationError(400, "Text content is required", "Reply must have text", "text")
	}

	// Ensure we have a valid token
	if err := c.EnsureValidToken(ctx); err != nil {
		return nil, err
	}

	containerID, err := c.createTextContainer(ctx, text)
	if err != nil {
		return nil, fmt.Errorf("failed to create reply container: %w", err)
	}

	return c.publishWhenReady(ctx, containerID, makeTextMatcher(text), "reply")
}

// ReplyToPost creates a text reply to a specific post. The content itself is
// not modified.
func (c *Client) ReplyToPost(ctx context.Context, postID PostID, content *PostContent) (*Post, error) {
	if !postID.Valid() {
		return nil, NewValidationError(400, ErrEmptyPostID, "Cannot reply without specifying the post to reply to", "post_id")
	}

	if content == nil {
		return nil, NewValidationError(400, "Content cannot be nil", "PostContent is required", "content")
	}

	reply := *content
	reply.ReplyTo = postID.String()
	return c.CreateReply(ctx, &reply)
}
