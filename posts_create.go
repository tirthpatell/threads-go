package threads

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// CreateTextPost creates a new text post on Threads
func (c *Client) CreateTextPost(ctx context.Context, content *TextPostContent) (*Post, error) {
	// Validate content according to API limits
	if err := c.ValidateTextPostContent(content); err != nil {
		return nil, err
	}

	if strings.TrimSpace(content.Text) == "" {
		return nil, NewValidationError(400, "Text content is required", "Post must have text", "text")
	}

	// Ensure we have a valid token
	if err := c.EnsureValidToken(ctx); err != nil {
		return nil, err
	}

	// Handle auto_publish_text flow differently
	if content.AutoPublishText {
		return c.createAndPublishTextPostDirectly(ctx, content)
	}

	// Standard container creation and publishing flow
	containerID, err := c.createTextContainer(ctx, content)
	if err != nil {
		return nil, fmt.Errorf("failed to create text container: %w", err)
	}

	return c.publishWhenReady(ctx, containerID, makeTextMatcher(content), "text post")
}

// CreateImagePost creates a new image post on Threads
func (c *Client) CreateImagePost(ctx context.Context, content *ImagePostContent) (*Post, error) {
	// Validate content according to API limits
	if err := c.ValidateImagePostContent(content); err != nil {
		return nil, err
	}

	if strings.TrimSpace(content.ImageURL) == "" {
		return nil, NewValidationError(400, "Image URL is required", "Post must have an image URL", "image_url")
	}

	// Ensure we have a valid token
	if err := c.EnsureValidToken(ctx); err != nil {
		return nil, err
	}

	// Create container first
	containerID, err := c.createImageContainer(ctx, content)
	if err != nil {
		return nil, fmt.Errorf("failed to create image container: %w", err)
	}

	return c.publishWhenReady(ctx, containerID, makeImageMatcher(content), "image post")
}

// CreateVideoPost creates a new video post on Threads. A long video can need
// more processing time than the default: see Config.ContainerPollTimeout.
func (c *Client) CreateVideoPost(ctx context.Context, content *VideoPostContent) (*Post, error) {
	// Validate content according to API limits
	if err := c.ValidateVideoPostContent(content); err != nil {
		return nil, err
	}

	if strings.TrimSpace(content.VideoURL) == "" {
		return nil, NewValidationError(400, "Video URL is required", "Post must have a video URL", "video_url")
	}

	// Ensure we have a valid token
	if err := c.EnsureValidToken(ctx); err != nil {
		return nil, err
	}

	// Create container first
	containerID, err := c.createVideoContainer(ctx, content)
	if err != nil {
		return nil, fmt.Errorf("failed to create video container: %w", err)
	}

	return c.publishWhenReady(ctx, containerID, makeVideoMatcher(content), "video post")
}

// CreateCarouselPost creates a new carousel post on Threads
func (c *Client) CreateCarouselPost(ctx context.Context, content *CarouselPostContent) (*Post, error) {
	// Validate content according to API limits
	if err := c.ValidateCarouselPostContent(content); err != nil {
		return nil, err
	}

	if len(content.Children) == 0 {
		return nil, NewValidationError(400, "Children containers are required", "Carousel post must have at least one child container", "children")
	}

	// Ensure we have a valid token
	if err := c.EnsureValidToken(ctx); err != nil {
		return nil, err
	}

	// Wait for all child containers to be ready in parallel
	// The Threads API requires child containers to be in FINISHED status
	type childResult struct {
		index int
		err   error
	}
	results := make(chan childResult, len(content.Children))
	parentCtx := ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	childCtx, cancelChildren := context.WithCancel(parentCtx)
	defer cancelChildren()
	pollAttempts, pollInterval := c.containerPoll()

	for i, childID := range content.Children {
		go func(index int, id string) {
			err := c.waitForContainerReady(childCtx, ContainerID(id), pollAttempts, pollInterval)
			results <- childResult{index, err}
		}(i, childID)
	}

	// The first failure cancels the siblings, whose errors then only say that
	var childErr error
	for range content.Children {
		if result := <-results; result.err != nil && childErr == nil {
			childErr = fmt.Errorf("child container %d (%s) not ready: %w", result.index+1, content.Children[result.index], result.err)
			cancelChildren()
		}
	}
	if childErr != nil {
		return nil, childErr
	}

	// Create container first
	containerID, err := c.createCarouselContainer(ctx, content)
	if err != nil {
		return nil, fmt.Errorf("failed to create carousel container: %w", err)
	}

	return c.publishWhenReady(ctx, containerID, makeCarouselMatcher(content), "carousel post")
}

// CreateQuotePost creates a quote post using any supported content type with a quoted post ID.
// This method acts as a router, directing to the appropriate creation method based on content type.
//
// Supported content types:
//   - *TextPostContent: Creates a text quote post
//   - *ImagePostContent: Creates an image quote post
//   - *VideoPostContent: Creates a video quote post
//   - *CarouselPostContent: Creates a carousel quote post
//
// The quotedPostID parameter specifies which post to quote. The content itself
// is not modified.
func (c *Client) CreateQuotePost(ctx context.Context, content interface{}, quotedPostID string) (*Post, error) {
	if strings.TrimSpace(quotedPostID) == "" {
		return nil, NewValidationError(400, "Quoted post ID is required", "Quote post must reference an existing post", "quoted_post_id")
	}

	// A nil content is passed on for the creation method to refuse
	switch v := content.(type) {
	case *TextPostContent:
		if v != nil {
			quote := *v
			quote.QuotedPostID = quotedPostID
			v = &quote
		}
		return c.CreateTextPost(ctx, v)

	case *ImagePostContent:
		if v != nil {
			quote := *v
			quote.QuotedPostID = quotedPostID
			v = &quote
		}
		return c.CreateImagePost(ctx, v)

	case *VideoPostContent:
		if v != nil {
			quote := *v
			quote.QuotedPostID = quotedPostID
			v = &quote
		}
		return c.CreateVideoPost(ctx, v)

	case *CarouselPostContent:
		if v != nil {
			quote := *v
			quote.QuotedPostID = quotedPostID
			v = &quote
		}
		return c.CreateCarouselPost(ctx, v)

	default:
		return nil, fmt.Errorf("unsupported content type for quote post: %T", content)
	}
}

// RepostPost reposts an existing post on Threads using the direct repost endpoint
func (c *Client) RepostPost(ctx context.Context, postID PostID) (*Post, error) {
	if !postID.Valid() {
		return nil, NewValidationError(400, ErrEmptyPostID, "Cannot repost without a post ID", "post_id")
	}

	// Ensure we have a valid token
	if err := c.EnsureValidToken(ctx); err != nil {
		return nil, err
	}

	// Use the direct repost endpoint
	path := fmt.Sprintf("/%s/repost", postID.String())
	resp, err := c.httpClient.POSTContext(ctx, path, nil, c.getAccessTokenSafe())
	if err != nil {
		return nil, fmt.Errorf("failed to create repost: %w", err)
	}

	if resp.StatusCode != 200 {
		return nil, c.handleAPIError(resp)
	}

	// Parse response to get repost ID
	var repostResp struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(resp.Body, &repostResp); err != nil {
		return nil, NewAPIError(resp.StatusCode, "Failed to parse repost response", err.Error(), resp.RequestID)
	}

	if repostResp.ID == "" {
		return nil, NewAPIError(resp.StatusCode, "Repost ID not returned", "API response missing repost ID", resp.RequestID)
	}

	return c.fetchPublishedPost(ctx, "", publishedPost{ID: repostResp.ID})
}

// CreateMediaContainer creates a media container for use in carousel posts
func (c *Client) CreateMediaContainer(ctx context.Context, mediaType, mediaURL, altText string) (ContainerID, error) {
	if mediaType == "" {
		return "", NewValidationError(400, "Media type is required", "Must specify IMAGE or VIDEO", "media_type")
	}

	if mediaURL == "" {
		return "", NewValidationError(400, "Media URL is required", "Must provide a valid media URL", "media_url")
	}

	// Validate media URL
	validator := NewValidator()
	if err := validator.ValidateMediaURL(mediaURL, strings.ToLower(mediaType)); err != nil {
		return "", err
	}

	// Ensure we have a valid token
	if err := c.EnsureValidToken(ctx); err != nil {
		return "", err
	}

	// Build container using builder pattern
	builder := NewContainerBuilder().
		SetMediaType(strings.ToUpper(mediaType)).
		SetIsCarouselItem(true).
		SetAltText(altText)

	// Set the appropriate URL parameter based on media type
	switch strings.ToUpper(mediaType) {
	case MediaTypeImage:
		builder.SetImageURL(mediaURL)
	case MediaTypeVideo:
		builder.SetVideoURL(mediaURL)
	default:
		return "", NewValidationError(400, "Invalid media type", "Media type must be IMAGE or VIDEO", "media_type")
	}

	containerID, err := c.createContainer(ctx, builder.Build())
	if err != nil {
		return "", err
	}

	return ConvertToContainerID(containerID), nil
}

// textContainerParams returns the container parameters for text content
func textContainerParams(content *TextPostContent) url.Values {
	return NewContainerBuilder().
		SetMediaType(MediaTypeText).
		SetText(content.Text).
		SetLinkAttachment(content.LinkAttachment).
		SetPollAttachment(content.PollAttachment).
		SetReplyControl(content.ReplyControl).
		SetReplyTo(content.ReplyTo).
		SetTopicTag(content.TopicTag).
		SetAllowlistedCountryCodes(content.AllowlistedCountryCodes).
		SetLocationID(content.LocationID).
		SetTextEntities(content.TextEntities).
		SetTextAttachment(content.TextAttachment).
		SetGIFAttachment(content.GIFAttachment).
		SetIsGhostPost(content.IsGhostPost).
		SetEnableReplyApprovals(content.EnableReplyApprovals).
		SetIsMadeWithAI(content.IsMadeWithAI).
		SetShareToInstagram(content.ShareToInstagram, content.ShareToInstagramDarkMode).
		SetAutoPublishText(content.AutoPublishText).
		SetQuotePostID(content.QuotedPostID).
		Build()
}

// createTextContainer creates a container for text content
func (c *Client) createTextContainer(ctx context.Context, content *TextPostContent) (string, error) {
	return c.createContainer(ctx, textContainerParams(content))
}

// createImageContainer creates a container for image content
func (c *Client) createImageContainer(ctx context.Context, content *ImagePostContent) (string, error) {
	builder := NewContainerBuilder().
		SetMediaType(MediaTypeImage).
		SetImageURL(content.ImageURL).
		SetText(content.Text).
		SetAltText(content.AltText).
		SetReplyControl(content.ReplyControl).
		SetReplyTo(content.ReplyTo).
		SetTopicTag(content.TopicTag).
		SetAllowlistedCountryCodes(content.AllowlistedCountryCodes).
		SetLocationID(content.LocationID).
		SetTextEntities(content.TextEntities).
		SetIsSpoilerMedia(content.IsSpoilerMedia).
		SetEnableReplyApprovals(content.EnableReplyApprovals).
		SetIsMadeWithAI(content.IsMadeWithAI).
		SetShareToInstagram(content.ShareToInstagram, content.ShareToInstagramDarkMode).
		SetQuotePostID(content.QuotedPostID)

	return c.createContainer(ctx, builder.Build())
}

// createVideoContainer creates a container for video content
func (c *Client) createVideoContainer(ctx context.Context, content *VideoPostContent) (string, error) {
	builder := NewContainerBuilder().
		SetMediaType(MediaTypeVideo).
		SetVideoURL(content.VideoURL).
		SetText(content.Text).
		SetAltText(content.AltText).
		SetReplyControl(content.ReplyControl).
		SetReplyTo(content.ReplyTo).
		SetTopicTag(content.TopicTag).
		SetAllowlistedCountryCodes(content.AllowlistedCountryCodes).
		SetLocationID(content.LocationID).
		SetTextEntities(content.TextEntities).
		SetIsSpoilerMedia(content.IsSpoilerMedia).
		SetEnableReplyApprovals(content.EnableReplyApprovals).
		SetIsMadeWithAI(content.IsMadeWithAI).
		SetShareToInstagram(content.ShareToInstagram, content.ShareToInstagramDarkMode).
		SetQuotePostID(content.QuotedPostID)

	return c.createContainer(ctx, builder.Build())
}

// createCarouselContainer creates a container for carousel content
func (c *Client) createCarouselContainer(ctx context.Context, content *CarouselPostContent) (string, error) {
	builder := NewContainerBuilder().
		SetMediaType(MediaTypeCarousel).
		SetText(content.Text).
		SetChildren(content.Children).
		SetReplyControl(content.ReplyControl).
		SetReplyTo(content.ReplyTo).
		SetTopicTag(content.TopicTag).
		SetAllowlistedCountryCodes(content.AllowlistedCountryCodes).
		SetLocationID(content.LocationID).
		SetTextEntities(content.TextEntities).
		SetIsSpoilerMedia(content.IsSpoilerMedia).
		SetEnableReplyApprovals(content.EnableReplyApprovals).
		SetIsMadeWithAI(content.IsMadeWithAI).
		SetShareToInstagram(content.ShareToInstagram, content.ShareToInstagramDarkMode).
		SetQuotePostID(content.QuotedPostID)

	return c.createContainer(ctx, builder.Build())
}

// createAndPublishTextPostDirectly creates and publishes a text post with one
// request, when auto_publish_text is true. Sending it twice would publish two
// posts, so it is not retried when its outcome is unknown.
func (c *Client) createAndPublishTextPostDirectly(ctx context.Context, content *TextPostContent) (*Post, error) {
	published, err := c.postForID(ctx, "threads", textContainerParams(content), true, "Post ID")
	if err != nil {
		return nil, err
	}
	return c.fetchPublishedPost(ctx, "", published)
}

// createContainer is a helper method to create containers with given parameters
func (c *Client) createContainer(ctx context.Context, params url.Values) (string, error) {
	container, err := c.postForID(ctx, "threads", params, false, "Container ID")
	return container.ID, err
}

// publishContainer publishes a created container. Publishing a container again
// is safe: the API returns the ID of the existing post.
func (c *Client) publishContainer(ctx context.Context, containerID string) (publishedPost, error) {
	if containerID == "" {
		return publishedPost{}, NewValidationError(400, ErrEmptyContainerID, "Cannot publish without container ID", "container_id")
	}
	return c.postForID(ctx, "threads_publish", url.Values{"creation_id": {containerID}}, false, "Post ID")
}

// publishedPost is the API's answer to a request that creates or publishes
type publishedPost struct {
	ID                     string `json:"id"`
	ShareToInstagramStatus string `json:"crossreshare_to_ig_status"`
}

// postForID sends a POST request to an edge of the authenticated user and
// returns the ID in the response. notIdempotent stops retries of a request
// whose outcome is unknown; idName names the ID in errors.
func (c *Client) postForID(ctx context.Context, edge string, params url.Values, notIdempotent bool, idName string) (publishedPost, error) {
	var result publishedPost

	token := c.currentToken()
	if !UserID(token.UserID).Valid() {
		return result, NewAuthenticationError(401, "Invalid user ID", "Token contains an invalid user ID")
	}

	resp, err := c.httpClient.Do(&RequestOptions{
		Method:        "POST",
		Path:          fmt.Sprintf("/%s/%s", token.UserID, edge),
		Body:          params,
		Context:       ctx,
		notIdempotent: notIdempotent,
	}, token.AccessToken)
	if err != nil {
		return result, err
	}

	if resp.StatusCode != 200 {
		return result, c.handleAPIError(resp)
	}

	if err := safeJSONUnmarshal(resp.Body, &result, edge+" response", resp.RequestID); err != nil {
		return publishedPost{}, err
	}

	if result.ID == "" {
		return result, NewAPIError(resp.StatusCode, idName+" not returned", "API response has no ID", resp.RequestID)
	}

	return result, nil
}

// publishWhenReady waits until the container can be published, publishes it and
// returns the post. match finds the post if the API reports a failure although
// it published; what names the post in errors.
func (c *Client) publishWhenReady(ctx context.Context, containerID string, match publishMatcher, what string) (*Post, error) {
	pollAttempts, pollInterval := c.containerPoll()
	if err := c.waitForContainerReady(ctx, ContainerID(containerID), pollAttempts, pollInterval); err != nil {
		return nil, fmt.Errorf("container not ready for publishing: %w", err)
	}

	publishStart := time.Now()
	published, err := c.publishContainer(ctx, containerID)
	if err != nil {
		return c.recoverOrWrap(ctx, containerID, publishStart, err, match, "failed to publish "+what)
	}

	return c.fetchPublishedPost(ctx, containerID, published)
}

// CreateContainer creates a media container from the parameters of a
// ContainerBuilder and returns its ID, without publishing it. Publish it within
// 24 hours with PublishContainer, once GetContainerStatus reports FINISHED.
func (c *Client) CreateContainer(ctx context.Context, params url.Values) (ContainerID, error) {
	if params.Get("media_type") == "" {
		return "", NewValidationError(400, "Media type is required", "Container parameters must have a media_type", "media_type")
	}
	if params.Get("auto_publish_text") == "true" {
		return "", NewValidationError(400, "Invalid container", "Use CreateTextPost with AutoPublishText to publish without a container", "auto_publish_text")
	}

	if err := c.EnsureValidToken(ctx); err != nil {
		return "", err
	}

	containerID, err := c.createContainer(ctx, params)
	return ContainerID(containerID), err
}

// PublishContainer publishes a container made by CreateContainer, or by a
// Create*Post method that returned a ContainerTimeoutError or PublishError. It
// waits for the container like the Create*Post methods. Publishing the same
// container again returns the existing post.
func (c *Client) PublishContainer(ctx context.Context, containerID ContainerID) (*Post, error) {
	if !containerID.Valid() {
		return nil, NewValidationError(400, ErrEmptyContainerID, "Cannot publish without container ID", "container_id")
	}

	if err := c.EnsureValidToken(ctx); err != nil {
		return nil, err
	}

	return c.publishWhenReady(ctx, containerID.String(), nil, "container")
}

// fetchPublishedPost returns the post the API has just published: the full post
// from GetPost, or with Config.SkipPostFetch set a Post holding only what the
// publish response said, without a request. A failed fetch is a PostFetchError.
func (c *Client) fetchPublishedPost(ctx context.Context, containerID string, published publishedPost) (*Post, error) {
	if cfg := c.getConfig(); cfg != nil && cfg.SkipPostFetch {
		return &Post{ID: published.ID, ShareToInstagramStatus: published.ShareToInstagramStatus}, nil
	}
	post, err := c.GetPost(ctx, ConvertToPostID(published.ID))
	if err != nil {
		return nil, &PostFetchError{
			PostID:                 published.ID,
			ContainerID:            containerID,
			Cause:                  err,
			ShareToInstagramStatus: published.ShareToInstagramStatus,
		}
	}
	post.ShareToInstagramStatus = published.ShareToInstagramStatus
	return post, nil
}

// containerPoll returns how many times and how often a new container's status is
// checked before publishing it. The first check does not wait.
func (c *Client) containerPoll() (maxAttempts int, interval time.Duration) {
	cfg := c.getConfig()
	interval = DefaultContainerPollInterval
	if cfg.ContainerPollInterval > 0 {
		interval = cfg.ContainerPollInterval
	}
	if cfg.ContainerPollTimeout > 0 {
		// Round up and add the first check, so the waits cover the timeout
		return int((cfg.ContainerPollTimeout+interval-1)/interval) + 1, interval
	}
	return int((containerPollTimeout + interval - 1) / interval), interval
}

// GetContainerStatus retrieves the status of a media container
// This is useful for checking if a video or image container has finished processing
// before attempting to publish it. Returns container status information including:
// - ID: The container ID
// - Status: Current status (IN_PROGRESS, FINISHED, PUBLISHED, ERROR, EXPIRED)
// - ErrorMessage: Error details if status is ERROR
func (c *Client) GetContainerStatus(ctx context.Context, containerID ContainerID) (*ContainerStatus, error) {
	return c.containerStatus(ctx, containerID, true)
}

func (c *Client) containerStatus(ctx context.Context, containerID ContainerID, retries bool) (*ContainerStatus, error) {
	if !containerID.Valid() {
		return nil, NewValidationError(400, ErrEmptyContainerID, "Cannot check status without container ID", "container_id")
	}

	var status ContainerStatus
	params := url.Values{"fields": {ContainerStatusFields}}
	if err := c.getJSONWithRetries(ctx, "/"+containerID.String(), params, &status, "container status response", retries); err != nil {
		return nil, fmt.Errorf("failed to get container status: %w", err)
	}

	if status.ID == "" {
		return nil, NewAPIError(200, "Container ID not returned", "API response missing container ID", "")
	}
	if status.Status == "" {
		return nil, NewAPIError(200, "Container status not returned", "API response missing container status", "")
	}

	return &status, nil
}

// waitForContainerReady polls the container status until it can be published.
// It returns a *ContainerError if the container fails or expires, a
// *ContainerTimeoutError if it is not ready in time, and ctx's error if ctx
// ends first.
func (c *Client) waitForContainerReady(ctx context.Context, containerID ContainerID, maxAttempts int, pollInterval time.Duration) error {
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			if err := sleepCtx(ctx, pollInterval); err != nil {
				return err
			}
		}

		status, err := c.GetContainerStatus(ctx, containerID)
		if err != nil {
			return fmt.Errorf("failed to check container status: %w", err)
		}

		switch status.Status {
		case ContainerStatusFinished, ContainerStatusPublished:
			return nil
		case ContainerStatusError, ContainerStatusExpired:
			return &ContainerError{ContainerID: containerID.String(), Status: status.Status, Message: status.ErrorMessage}
		}
	}

	return &ContainerTimeoutError{ContainerID: containerID.String(), Attempts: maxAttempts}
}
