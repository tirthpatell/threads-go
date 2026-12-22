package threads

import "time"

// Constants and limits for the Threads API.
// These values are based on the official API documentation and may change.
// Always refer to the latest Threads API documentation for current limits.

// API Limits
const (
	// Text limits
	MaxTextLength           = 500   // Maximum characters for post text; the API counts an emoji as its UTF-8 bytes
	MaxTextAttachmentLength = 10000 // Maximum characters for text attachment plaintext
	MaxTextEntities         = 10    // Maximum text spoiler entities per post
	MaxLinks                = 5     // Maximum number of links in a post

	// Pagination limits
	MaxPostsPerRequest = 100 // Maximum posts per API request
	DefaultPostsLimit  = 25  // Default number of posts if not specified

	// Carousel limits
	MinCarouselItems = 2  // Minimum items in a carousel
	MaxCarouselItems = 20 // Maximum items in a carousel

	// Reply processing

	// ReplyPublishDelay was the fixed wait of CreateReply before publishing.
	//
	// Deprecated: CreateReply checks the container's status instead.
	ReplyPublishDelay = 10 * time.Second

	// Poll limits
	MinPollOptions      = 2  // Minimum poll options (A and B required)
	MaxPollOptions      = 4  // Maximum poll options
	MaxPollOptionLength = 25 // Maximum characters per poll option

	// Alt text limits
	MaxAltTextLength = 1000 // Maximum characters for alt text

	// Search constraints
	MinSearchTimestamp = 1688540400 // Minimum timestamp for search queries (July 5, 2023)

	// oEmbed limits
	MinOEmbedWidth = 320 // Minimum maxwidth of an embed in pixels
	MaxOEmbedWidth = 658 // Maximum maxwidth of an embed in pixels

	// Library version
	Version = "1.16.0"

	// HTTP client defaults
	DefaultHTTPTimeout         = 30 * time.Second // Default HTTP request timeout
	DefaultMaxResponseBodySize = 16 << 20         // Default maximum response body size (16 MiB)
	DefaultUserAgent           = "threads-go/" + Version
)

// API Endpoints
const (
	BaseAPIURL = "https://graph.threads.net"
)

// Token types
const (
	TokenTypeBearer = "Bearer" // Canonical token_type; the API returns it lowercase
)

// Field Sets for API requests
const (
	// Poll fields. For a plain poll_attachment the API returns only the options,
	// without the votes.
	PollFields = "poll_attachment{option_a,option_b,option_c,option_d,option_a_votes_percentage,option_b_votes_percentage,option_c_votes_percentage,option_d_votes_percentage,total_votes,expiration_timestamp}"

	// Post fields
	PostExtendedFields = "id,media_product_type,media_type,media_url,permalink,owner,username,text,timestamp,shortcode,thumbnail_url,children,is_quote_post,alt_text,link_attachment_url,has_replies,reply_audience,quoted_post,reposted_post,gif_url,is_verified,profile_picture_url," + PollFields + ",topic_tag,is_spoiler_media,text_entities,text_attachment,location_id,location,allowlisted_country_codes,ghost_post_status,ghost_post_expiration_timestamp,is_reply,root_post,replied_to,is_reply_owned_by_me,hide_status,reply_approval_status"

	// Public post fields, for posts of other users: PostExtendedFields without
	// owner and allowlisted_country_codes, which only the author can read. The API
	// refuses the whole request over the latter.
	PublicPostFields = "id,media_product_type,media_type,media_url,permalink,username,text,timestamp,shortcode,thumbnail_url,children,is_quote_post,alt_text,link_attachment_url,has_replies,reply_audience,quoted_post,reposted_post,gif_url,is_verified,profile_picture_url," + PollFields + ",topic_tag,is_spoiler_media,text_entities,text_attachment,location_id,location,ghost_post_status,ghost_post_expiration_timestamp,is_reply,root_post,replied_to,is_reply_owned_by_me,hide_status,reply_approval_status"

	// Ghost Post fields
	GhostPostFields = "id,media_product_type,media_type,media_url,permalink,owner,username,text,timestamp,shortcode,thumbnail_url,ghost_post_status,ghost_post_expiration_timestamp"

	// User fields
	UserProfileFields = "id,username,name,threads_profile_picture_url,threads_biography,is_verified"

	// Reply fields (includes additional reply-specific fields)
	ReplyFields = "id,media_product_type,media_type,media_url,permalink,username,text,timestamp,shortcode,thumbnail_url,children,is_quote_post,has_replies,root_post,replied_to,is_reply,is_reply_owned_by_me,reply_audience,quoted_post,reposted_post,gif_url,alt_text,hide_status," + PollFields + ",topic_tag,is_verified,profile_picture_url,reply_approval_status"

	// Trending topic post fields
	TrendingPostFields = "id,username,text,timestamp,media_type,media_url,gif_url,permalink"

	// Container status fields
	ContainerStatusFields = "id,status,error_message"

	// Location fields
	LocationFields = "id,address,name,city,country,latitude,longitude,postal_code"

	// Publishing limit fields
	PublishingLimitFields = "quota_usage,config,reply_quota_usage,reply_config,delete_quota_usage,delete_config,location_search_quota_usage,location_search_config,search_quota_usage,search_config"
)

// Container Status values
const (
	ContainerStatusInProgress = "IN_PROGRESS"
	ContainerStatusFinished   = "FINISHED"
	ContainerStatusPublished  = "PUBLISHED"
	ContainerStatusError      = "ERROR"
	ContainerStatusExpired    = "EXPIRED"

	// Container polling configuration
	DefaultContainerPollMaxAttempts = 30              // Maximum number of polling attempts
	DefaultContainerPollInterval    = 1 * time.Second // Interval between polling attempts

	// Limits for Config.ContainerPollInterval. Within the default timeout an
	// interval longer than the default would only mean fewer checks in the same
	// time; it makes sense once ContainerPollTimeout is longer.
	minContainerPollInterval     = 100 * time.Millisecond
	maxContainerPollInterval     = DefaultContainerPollInterval
	maxLongContainerPollInterval = time.Minute
	containerPollTimeout         = DefaultContainerPollMaxAttempts * DefaultContainerPollInterval
)

// Media Types
const (
	MediaTypeText     = "TEXT"
	MediaTypeImage    = "IMAGE"
	MediaTypeVideo    = "VIDEO"
	MediaTypeCarousel = "CAROUSEL"

	// Response media types (returned by the API when retrieving posts)
	MediaTypeResponseText     = "TEXT_POST"
	MediaTypeResponseCarousel = "CAROUSEL_ALBUM"
	MediaTypeAudio            = "AUDIO"
	MediaTypeRepostFacade     = "REPOST_FACADE"
)

// Container error messages returned by the API
const (
	ContainerErrFailedDownloadingVideo    = "FAILED_DOWNLOADING_VIDEO"
	ContainerErrFailedProcessingAudio     = "FAILED_PROCESSING_AUDIO"
	ContainerErrFailedProcessingVideo     = "FAILED_PROCESSING_VIDEO"
	ContainerErrInvalidAspectRatio        = "INVALID_ASPEC_RATIO" // Note: API has typo "ASPEC"
	ContainerErrInvalidBitRate            = "INVALID_BIT_RATE"
	ContainerErrInvalidDuration           = "INVALID_DURATION"
	ContainerErrInvalidFrameRate          = "INVALID_FRAME_RATE"
	ContainerErrInvalidAudioChannels      = "INVALID_AUDIO_CHANNELS"
	ContainerErrInvalidAudioChannelLayout = "INVALID_AUDIO_CHANNEL_LAYOUT"
	ContainerErrUnknown                   = "UNKNOWN"
)

// Error messages
const (
	ErrEmptyPostID      = "Post ID is required"
	ErrEmptyUserID      = "User ID is required"
	ErrEmptyContainerID = "Container ID is required"
	ErrEmptySearchQuery = "Search query is required"
	ErrEmptyTrendID     = "Trend ID is required"
)

// API Error Codes returned by the Threads API
const (
	// ErrCodeLinkLimitExceeded is returned when a post contains more than 5 unique links.
	// This error occurs during media container creation (POST /{threads-user-id}/threads).
	// Reduce the number of unique links to 5 or fewer to resolve.
	ErrCodeLinkLimitExceeded = "THREADS_API__LINK_LIMIT_EXCEEDED"

	// ErrCodeFeatureNotAvailable is returned when a feature is not available for the user.
	// For example, geo-gating requires feature approval before it can be used.
	ErrCodeFeatureNotAvailable = "THREADS_API__FEATURE_NOT_AVAILABLE"

	// ErrCodeGeoGatingInvalidCountryCodes is returned when invalid country codes
	// are provided for geo-gated posts.
	ErrCodeGeoGatingInvalidCountryCodes = "THREADS_API__GEO_GATING_INVALID_COUNTRY_CODES"
)
