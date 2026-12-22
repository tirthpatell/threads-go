package threads

import (
	"encoding/json"
	"strings"
	"time"
)

// Time is a custom time type that handles Threads API timestamp format.
// For timestamp format details, see: https://developers.facebook.com/documentation/threads/reference
type Time struct {
	time.Time
}

// UnmarshalJSON implements json.Unmarshaler for Time
func (t *Time) UnmarshalJSON(data []byte) error {
	// Remove quotes from JSON string
	str := strings.Trim(string(data), `"`)
	if str == "" || str == "null" {
		return nil
	}

	// Try different timestamp formats used by Threads API
	formats := []string{
		"2006-01-02T15:04:05+0000", // Threads API format
		"2006-01-02T15:04:05Z",     // ISO 8601 UTC
		time.RFC3339,               // Standard RFC3339
		"2006-01-02T15:04:05-0700", // With timezone offset
	}

	for _, format := range formats {
		if parsedTime, err := time.Parse(format, str); err == nil {
			t.Time = parsedTime
			return nil
		}
	}

	// If all formats fail, try the default time.Time unmarshalling
	return t.Time.UnmarshalJSON(data)
}

// MarshalJSON implements json.Marshaler for Time
func (t Time) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.Format(time.RFC3339))
}

// Post represents a Threads post with all its metadata and content.
// This is the primary data structure returned by most post-related API operations.
// Posts can contain text, images, videos, carousels, or be quote/reply posts.
type Post struct {
	ID                string        `json:"id"`
	Text              string        `json:"text,omitempty"`
	MediaType         string        `json:"media_type,omitempty"`
	MediaURL          string        `json:"media_url,omitempty"`
	Permalink         string        `json:"permalink"`
	Timestamp         Time          `json:"timestamp"`
	Username          string        `json:"username"`
	Owner             *PostOwner    `json:"owner,omitempty"`
	IsReply           bool          `json:"is_reply"`
	ReplyTo           string        `json:"reply_to,omitempty"`
	MediaProductType  string        `json:"media_product_type"`
	Shortcode         string        `json:"shortcode,omitempty"`
	ThumbnailURL      string        `json:"thumbnail_url,omitempty"`
	AltText           string        `json:"alt_text,omitempty"`
	Children          *ChildrenData `json:"children,omitempty"`
	IsQuotePost       bool          `json:"is_quote_post,omitempty"`
	LinkAttachmentURL string        `json:"link_attachment_url,omitempty"`
	HasReplies        bool          `json:"has_replies,omitempty"`
	ReplyAudience     ReplyAudience `json:"reply_audience,omitempty"`
	QuotedPost        *Post         `json:"quoted_post,omitempty"`
	RepostedPost      *Post         `json:"reposted_post,omitempty"`
	GifURL            string        `json:"gif_url,omitempty"`
	PollAttachment    *PollResult   `json:"poll_attachment,omitempty"`
	RootPost          *Post         `json:"root_post,omitempty"`
	RepliedTo         *Post         `json:"replied_to,omitempty"`
	IsReplyOwnedByMe  bool          `json:"is_reply_owned_by_me,omitempty"`
	HideStatus        HideStatus    `json:"hide_status,omitempty"`
	TopicTag          string        `json:"topic_tag,omitempty"`
	GhostPostStatus   string        `json:"ghost_post_status,omitempty"`
	// GhostPostExpirationTimestamp is only present for ghost posts (ghost_post_status != "").
	// Go 1.24 and later omit it from marshalled JSON when it is zero.
	GhostPostExpirationTimestamp Time `json:"ghost_post_expiration_timestamp,omitzero"`
	// IsVerified indicates if the post author's profile is verified on Threads.
	// Available for replies and mentions. For conversations, only available on direct replies.
	IsVerified bool `json:"is_verified,omitempty"`
	// ProfilePictureURL is the URL of the post author's profile picture on Threads.
	// Available for replies and mentions. For conversations, only available on direct replies.
	ProfilePictureURL string `json:"profile_picture_url,omitempty"`
	// ReplyApprovalStatus is the approval status of a pending reply ("pending" or "ignored")
	ReplyApprovalStatus     string                `json:"reply_approval_status,omitempty"`
	IsSpoilerMedia          bool                  `json:"is_spoiler_media,omitempty"`
	TextEntities            *TextEntitiesResponse `json:"text_entities,omitempty"`
	TextAttachment          *TextAttachment       `json:"text_attachment,omitempty"`
	AllowlistedCountryCodes []string              `json:"allowlisted_country_codes,omitempty"`
	LocationID              string                `json:"location_id,omitempty"`
	// Location has only the ID and Name; GetLocation returns the rest.
	Location *Location `json:"location,omitempty"`
	// ShareToInstagramStatus is "SUCCESS" or "FAILED" on a post just published with
	// ShareToInstagram. Empty means the API did not say whether the Story was created.
	ShareToInstagramStatus string `json:"crossreshare_to_ig_status,omitempty"`
}

// RecentSearch represents a recently searched keyword with its timestamp
type RecentSearch struct {
	Query     string `json:"query"`
	Timestamp int64  `json:"timestamp"`
}

// User represents a Threads user profile with app-scoped data.
// The user ID and other fields are specific to your app and cannot be used
// with other apps. Contains basic profile information accessible via API.
type User struct {
	ID                       string         `json:"id"`
	Username                 string         `json:"username"`
	Name                     string         `json:"name,omitempty"`                       // Available with appropriate fields
	ProfilePicURL            string         `json:"profile_pic_url,omitempty"`            // Maps to threads_profile_picture_url
	Biography                string         `json:"biography,omitempty"`                  // Maps to threads_biography
	Website                  string         `json:"website,omitempty"`                    // Never set: the API has no such field
	FollowersCount           int            `json:"followers_count"`                      // Never set: use AccountInsightFollowersCount
	MediaCount               int            `json:"media_count"`                          // Never set: the API has no such field
	IsVerified               bool           `json:"is_verified,omitempty"`                // Available with is_verified field
	IsEligibleForGeoGating   bool           `json:"is_eligible_for_geo_gating,omitempty"` // Whether geo-gating is available for this user
	RecentlySearchedKeywords []RecentSearch `json:"recently_searched_keywords,omitempty"` // Recently searched keywords with timestamps
}

// PublicUser represents a public Threads user profile retrieved via the
// threads_profile_discovery scope. The likes, quotes, replies, reposts and views
// counts cover the past 7 days.
type PublicUser struct {
	Username          string `json:"username"`
	Name              string `json:"name"`
	ProfilePictureURL string `json:"profile_picture_url"`
	Biography         string `json:"biography"`
	IsVerified        bool   `json:"is_verified"`
	FollowerCount     int    `json:"follower_count"`
	LikesCount        int    `json:"likes_count"`
	QuotesCount       int    `json:"quotes_count"`
	RepliesCount      int    `json:"replies_count"`
	RepostsCount      int    `json:"reposts_count"`
	ViewsCount        int    `json:"views_count"`
}

// PostContent is the content of a text reply made with CreateReply or
// ReplyToPost. For everything else, use TextPostContent, ImagePostContent, etc.
type PostContent struct {
	Text      string `json:"text,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	ReplyTo   string `json:"reply_to_id,omitempty"`
}

// TextPostContent represents content for text posts.
// Set QuotedPostID to create a quote post, or leave empty for regular text posts.
type TextPostContent struct {
	Text string `json:"text"`
	// LinkAttachment is shown as a link preview. A link to a Threads post quotes
	// that post instead, and is ignored when QuotedPostID is also set.
	LinkAttachment          string          `json:"link_attachment,omitempty"`
	PollAttachment          *PollAttachment `json:"poll_attachment,omitempty"`
	ReplyControl            ReplyControl    `json:"reply_control,omitempty"`
	ReplyTo                 string          `json:"reply_to_id,omitempty"`
	TopicTag                string          `json:"topic_tag,omitempty"`
	AllowlistedCountryCodes []string        `json:"allowlisted_country_codes,omitempty"`
	LocationID              string          `json:"location_id,omitempty"`
	// AutoPublishText publishes with a single request instead of creating and then
	// publishing a container. That request is not retried when its outcome is
	// unknown, as a second one could publish the post twice.
	AutoPublishText bool `json:"auto_publish_text,omitempty"`
	// QuotedPostID makes this a quote post when provided
	// Leave empty for regular text posts
	QuotedPostID string `json:"quoted_post_id,omitempty"`
	// TextEntities marks specific text ranges as spoilers
	// Max 10 entities per post. Each entity specifies offset and length of spoiler text.
	TextEntities []TextEntity `json:"text_entities,omitempty"`
	// TextAttachment allows adding longer text content with styling
	// Can only be used with TEXT-only posts (not with polls or other media types)
	// Max 10,000 characters in plaintext field
	TextAttachment *TextAttachment `json:"text_attachment,omitempty"`
	// GIFAttachment allows attaching a GIF to the text post
	// Can only be used with TEXT-only posts (not with image, video, or carousel posts)
	// GIPHY is the only provider Threads supports
	GIFAttachment *GIFAttachment `json:"gif_attachment,omitempty"`
	// IsGhostPost marks the post as a ghost post (text-only, expires in 24h, no replies allowed)
	IsGhostPost bool `json:"is_ghost_post,omitempty"`
	// EnableReplyApprovals enables reply approvals on the post; replies must be approved before publishing
	EnableReplyApprovals bool `json:"enable_reply_approvals,omitempty"`
	// IsMadeWithAI labels the post as containing AI-generated content (shows the "AI info" label).
	// Leaving it false adds no self-disclosure but does not prevent Meta's automatic AI labeling.
	IsMadeWithAI bool `json:"is_made_with_ai,omitempty"`
	// ShareToInstagram also shares the post as a Story on the linked Instagram account.
	// Needs the threads_share_to_instagram scope; Post.ShareToInstagramStatus has the result.
	ShareToInstagram bool `json:"crossreshare_to_ig,omitempty"`
	// ShareToInstagramDarkMode renders that Story in dark mode.
	ShareToInstagramDarkMode bool `json:"crossreshare_to_ig_dark_mode,omitempty"`
}

// ImagePostContent represents content for image posts.
// Set QuotedPostID to create a quote post, or leave empty for regular image posts.
type ImagePostContent struct {
	Text                    string       `json:"text,omitempty"`
	ImageURL                string       `json:"image_url"`
	AltText                 string       `json:"alt_text,omitempty"`
	ReplyControl            ReplyControl `json:"reply_control,omitempty"`
	ReplyTo                 string       `json:"reply_to_id,omitempty"`
	TopicTag                string       `json:"topic_tag,omitempty"`
	AllowlistedCountryCodes []string     `json:"allowlisted_country_codes,omitempty"`
	LocationID              string       `json:"location_id,omitempty"`
	// QuotedPostID makes this a quote post when provided
	// Leave empty for regular posts
	QuotedPostID string `json:"quoted_post_id,omitempty"`
	// TextEntities marks specific text ranges as spoilers
	// Max 10 entities per post. Each entity specifies offset and length of spoiler text.
	TextEntities []TextEntity `json:"text_entities,omitempty"`
	// IsSpoilerMedia marks the image as a spoiler
	IsSpoilerMedia bool `json:"is_spoiler_media,omitempty"`
	// EnableReplyApprovals enables reply approvals on the post; replies must be approved before publishing
	EnableReplyApprovals bool `json:"enable_reply_approvals,omitempty"`
	// IsMadeWithAI labels the post as containing AI-generated content (shows the "AI info" label).
	// Leaving it false adds no self-disclosure but does not prevent Meta's automatic AI labeling.
	IsMadeWithAI bool `json:"is_made_with_ai,omitempty"`
	// ShareToInstagram also shares the post as a Story on the linked Instagram account.
	// Needs the threads_share_to_instagram scope; Post.ShareToInstagramStatus has the result.
	ShareToInstagram bool `json:"crossreshare_to_ig,omitempty"`
	// ShareToInstagramDarkMode renders that Story in dark mode.
	ShareToInstagramDarkMode bool `json:"crossreshare_to_ig_dark_mode,omitempty"`
}

// VideoPostContent represents content for video posts.
// Set QuotedPostID to create a quote post, or leave empty for regular video posts.
type VideoPostContent struct {
	Text                    string       `json:"text,omitempty"`
	VideoURL                string       `json:"video_url"`
	AltText                 string       `json:"alt_text,omitempty"`
	ReplyControl            ReplyControl `json:"reply_control,omitempty"`
	ReplyTo                 string       `json:"reply_to_id,omitempty"`
	TopicTag                string       `json:"topic_tag,omitempty"`
	AllowlistedCountryCodes []string     `json:"allowlisted_country_codes,omitempty"`
	LocationID              string       `json:"location_id,omitempty"`
	// QuotedPostID makes this a quote post when provided
	// Leave empty for regular posts
	QuotedPostID string `json:"quoted_post_id,omitempty"`
	// TextEntities marks specific text ranges as spoilers
	// Max 10 entities per post. Each entity specifies offset and length of spoiler text.
	TextEntities []TextEntity `json:"text_entities,omitempty"`
	// IsSpoilerMedia marks the video as a spoiler
	IsSpoilerMedia bool `json:"is_spoiler_media,omitempty"`
	// EnableReplyApprovals enables reply approvals on the post; replies must be approved before publishing
	EnableReplyApprovals bool `json:"enable_reply_approvals,omitempty"`
	// IsMadeWithAI labels the post as containing AI-generated content (shows the "AI info" label).
	// Leaving it false adds no self-disclosure but does not prevent Meta's automatic AI labeling.
	IsMadeWithAI bool `json:"is_made_with_ai,omitempty"`
	// ShareToInstagram also shares the post as a Story on the linked Instagram account.
	// Needs the threads_share_to_instagram scope; Post.ShareToInstagramStatus has the result.
	ShareToInstagram bool `json:"crossreshare_to_ig,omitempty"`
	// ShareToInstagramDarkMode renders that Story in dark mode.
	ShareToInstagramDarkMode bool `json:"crossreshare_to_ig_dark_mode,omitempty"`
}

// CarouselPostContent represents content for carousel posts.
// Set QuotedPostID to create a quote post, or leave empty for regular carousel posts.
type CarouselPostContent struct {
	Text                    string       `json:"text,omitempty"`
	Children                []string     `json:"children"` // Container IDs
	ReplyControl            ReplyControl `json:"reply_control,omitempty"`
	ReplyTo                 string       `json:"reply_to_id,omitempty"`
	TopicTag                string       `json:"topic_tag,omitempty"`
	AllowlistedCountryCodes []string     `json:"allowlisted_country_codes,omitempty"`
	LocationID              string       `json:"location_id,omitempty"`
	// QuotedPostID makes this a quote post when provided
	// Leave empty for regular posts
	QuotedPostID string `json:"quoted_post_id,omitempty"`
	// TextEntities marks specific text ranges as spoilers
	// Max 10 entities per post. Each entity specifies offset and length of spoiler text.
	TextEntities []TextEntity `json:"text_entities,omitempty"`
	// IsSpoilerMedia marks ALL carousel media (images/videos) as spoilers
	IsSpoilerMedia bool `json:"is_spoiler_media,omitempty"`
	// EnableReplyApprovals enables reply approvals on the post; replies must be approved before publishing
	EnableReplyApprovals bool `json:"enable_reply_approvals,omitempty"`
	// IsMadeWithAI labels the post as containing AI-generated content (shows the "AI info" label).
	// Leaving it false adds no self-disclosure but does not prevent Meta's automatic AI labeling.
	IsMadeWithAI bool `json:"is_made_with_ai,omitempty"`
	// ShareToInstagram also shares the post as a Story on the linked Instagram account.
	// Needs the threads_share_to_instagram scope; Post.ShareToInstagramStatus has the result.
	ShareToInstagram bool `json:"crossreshare_to_ig,omitempty"`
	// ShareToInstagramDarkMode renders that Story in dark mode.
	ShareToInstagramDarkMode bool `json:"crossreshare_to_ig_dark_mode,omitempty"`
}

// ReplyControl defines who can reply to a post
type ReplyControl string

const (
	// ReplyControlEveryone allows anyone to reply to the post
	ReplyControlEveryone ReplyControl = "everyone"
	// ReplyControlAccountsYouFollow allows only accounts you follow to reply
	ReplyControlAccountsYouFollow ReplyControl = "accounts_you_follow"
	// ReplyControlMentioned allows only mentioned users to reply
	ReplyControlMentioned ReplyControl = "mentioned_only"
	// ReplyControlParentPostAuthorOnly allows only the parent post author to reply
	ReplyControlParentPostAuthorOnly ReplyControl = "parent_post_author_only"
	// ReplyControlFollowersOnly allows only followers to reply to the post
	ReplyControlFollowersOnly ReplyControl = "followers_only"
)

// ReplyAudience represents the audience restriction returned by the API when reading posts.
// This is the read-side counterpart to ReplyControl (which is used for creation).
// The API returns reply_audience in UPPERCASE values.
type ReplyAudience string

const (
	ReplyAudienceEveryone             ReplyAudience = "EVERYONE"
	ReplyAudienceAccountsYouFollow    ReplyAudience = "ACCOUNTS_YOU_FOLLOW"
	ReplyAudienceMentionedOnly        ReplyAudience = "MENTIONED_ONLY"
	ReplyAudienceParentPostAuthorOnly ReplyAudience = "PARENT_POST_AUTHOR_ONLY"
	ReplyAudienceFollowersOnly        ReplyAudience = "FOLLOWERS_ONLY"
)

// HideStatus represents the visibility status of a reply
type HideStatus string

const (
	HideStatusNotHushed  HideStatus = "NOT_HUSHED"
	HideStatusUnhushed   HideStatus = "UNHUSHED"
	HideStatusHidden     HideStatus = "HIDDEN"
	HideStatusCovered    HideStatus = "COVERED"
	HideStatusBlocked    HideStatus = "BLOCKED"
	HideStatusRestricted HideStatus = "RESTRICTED"
)

// PostsResponse represents a paginated response containing multiple posts.
// Use the Paging field to navigate through large result sets.
// This is returned by endpoints like GetUserPosts, KeywordSearch, etc.
type PostsResponse struct {
	Data   []Post `json:"data"`
	Paging Paging `json:"paging"`
}

// RepliesResponse represents a paginated response containing reply posts.
// Use the Paging field to navigate through conversation threads.
// This is returned by endpoints like GetReplies, GetConversation, etc.
type RepliesResponse struct {
	Data   []Post `json:"data"`
	Paging Paging `json:"paging"`
}

// InsightsResponse represents analytics and insights data for posts or user profiles.
// Contains an array of Insight objects with various metrics like views, likes, replies.
// Requires threads_manage_insights scope.
type InsightsResponse struct {
	Data []Insight `json:"data"`
}

// Insight represents an individual analytics metric with its values over time.
// Common metrics include views, likes, replies, reposts, quotes, follows, etc.
// The Period field indicates the time aggregation (e.g., "day", "week", "lifetime").
type Insight struct {
	Name        string      `json:"name"`
	Period      string      `json:"period"`
	Values      []Value     `json:"values"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	ID          string      `json:"id"`
	TotalValue  *TotalValue `json:"total_value,omitempty"`
	// LinkTotalValues holds the clicks metric, one entry per URL.
	LinkTotalValues []TotalValue `json:"link_total_values,omitempty"`
}

// Value represents a metric value with optional timestamp
type Value struct {
	Value   int    `json:"value"`
	EndTime string `json:"end_time,omitempty"`
}

// TotalValue represents an aggregated metric value
type TotalValue struct {
	Value   int    `json:"value"`
	LinkURL string `json:"link_url,omitempty"` // URL for click metrics
	// Breakdowns holds the follower_demographics metric.
	Breakdowns []InsightBreakdown `json:"breakdowns,omitempty"`
}

// InsightBreakdown is a metric split by the dimensions in DimensionKeys, such
// as "country".
type InsightBreakdown struct {
	DimensionKeys []string                 `json:"dimension_keys"`
	Results       []InsightBreakdownResult `json:"results"`
}

// InsightBreakdownResult is the value for one combination of dimensions.
// DimensionValues, such as "US", are in the order of DimensionKeys.
type InsightBreakdownResult struct {
	DimensionValues []string `json:"dimension_values"`
	Value           int      `json:"value"`
}

// Paging represents pagination information for navigating through result sets.
// Use Before/After cursors to fetch previous/next pages of results.
// The direct Before/After fields are deprecated; use Cursors instead.
type Paging struct {
	Cursors *PagingCursors `json:"cursors,omitempty"`
	Before  string         `json:"before,omitempty"` // Deprecated: use Cursors.Before
	After   string         `json:"after,omitempty"`  // Deprecated: use Cursors.After
}

// PagingCursors represents cursor-based pagination for efficient data retrieval.
// Before fetches the page in front of this one, After the page that follows it.
// These are opaque strings that should not be modified.
type PagingCursors struct {
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// PaginationOptions represents standard pagination parameters for API requests.
// Limit controls the number of results per page (max varies by endpoint).
// Use Before/After cursors from previous responses to navigate pages. The API
// refuses a request with both.
type PaginationOptions struct {
	Limit  int    `json:"limit,omitempty"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// PostsOptions represents enhanced options for posts requests with time filtering
type PostsOptions struct {
	Limit  int    `json:"limit,omitempty"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	Since  int64  `json:"since,omitempty"` // Unix timestamp
	Until  int64  `json:"until,omitempty"` // Unix timestamp
	// Fields lists the post fields to request. Empty requests the method's
	// default set. A field the app lacks the permission for fails the request.
	Fields []string `json:"fields,omitempty"`
}

// fields returns the comma-separated fields to request, or defaults when
// opts sets none.
func (opts *PostsOptions) fields(defaults string) string {
	if opts == nil {
		return defaults
	}
	return fieldsOr(opts.Fields, defaults)
}

// fieldsOr returns fields as a comma-separated list, or defaults if empty.
func fieldsOr(fields []string, defaults string) string {
	if len(fields) == 0 {
		return defaults
	}
	return strings.Join(fields, ",")
}

// RepliesOptions represents options for replies and conversation requests
type RepliesOptions struct {
	Limit   int    `json:"limit,omitempty"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after,omitempty"`
	Reverse *bool  `json:"reverse,omitempty"` // true for reverse chronological, false for chronological (default: true)
	// Fields lists the reply fields to request. Empty requests ReplyFields.
	Fields []string `json:"fields,omitempty"`
}

// ApprovalStatus represents the approval status filter for pending replies
type ApprovalStatus string

const (
	// ApprovalStatusPending filters to show only pending replies
	ApprovalStatusPending ApprovalStatus = "pending"
	// ApprovalStatusIgnored filters to show only ignored replies
	ApprovalStatusIgnored ApprovalStatus = "ignored"
)

// PendingRepliesOptions represents options for retrieving pending replies
type PendingRepliesOptions struct {
	Limit          int            `json:"limit,omitempty"`
	Before         string         `json:"before,omitempty"`
	After          string         `json:"after,omitempty"`
	Reverse        *bool          `json:"reverse,omitempty"`         // true for reverse chronological (default), false for chronological
	ApprovalStatus ApprovalStatus `json:"approval_status,omitempty"` // Filter by approval status: "pending" or "ignored"
	// Fields lists the reply fields to request. Empty requests ReplyFields.
	Fields []string `json:"fields,omitempty"`
}

// SearchOptions represents options for keyword and topic tag search
type SearchOptions struct {
	SearchType     SearchType `json:"search_type,omitempty"`
	SearchMode     SearchMode `json:"search_mode,omitempty"`
	MediaType      string     `json:"media_type,omitempty"`      // Filter by media type: TEXT, IMAGE, or VIDEO
	AuthorUsername string     `json:"author_username,omitempty"` // Filter by author username (exact match, without @)
	Limit          int        `json:"limit,omitempty"`
	Since          int64      `json:"since,omitempty"` // Unix timestamp (must be >= 1688540400)
	Until          int64      `json:"until,omitempty"` // Unix timestamp
	Before         string     `json:"before,omitempty"`
	After          string     `json:"after,omitempty"`
	// Fields lists the post fields to request. Empty requests PublicPostFields.
	Fields []string `json:"fields,omitempty"`
}

// SearchType defines the search behavior
type SearchType string

const (
	// SearchTypeTop represents most popular search results (default)
	SearchTypeTop SearchType = "TOP"
	// SearchTypeRecent represents most recent search results
	SearchTypeRecent SearchType = "RECENT"
)

// SearchMode defines the search mode
type SearchMode string

const (
	// SearchModeKeyword treats query as keyword (default)
	SearchModeKeyword SearchMode = "KEYWORD"
	// SearchModeTag treats query as topic tag
	SearchModeTag SearchMode = "TAG"
)

// TrendingTopic is a topic currently trending on Threads in one country.
type TrendingTopic struct {
	TrendID TrendID `json:"trend_id"`
	Title   string  `json:"title"`
	// Description is not returned for every country.
	Description string `json:"description,omitempty"`
}

// TrendingTopicsResponse is the response of GetTrendingTopics.
type TrendingTopicsResponse struct {
	Trends []TrendingTopic `json:"trends"`
}

// TrendingPostType selects which posts of a trending topic to return
type TrendingPostType string

const (
	// TrendingPostTypeTop returns the top posts of a trend
	TrendingPostTypeTop TrendingPostType = "top"
	// TrendingPostTypeRecent returns the most recent posts of a trend
	TrendingPostTypeRecent TrendingPostType = "recent"
)

// TrendingPostsOptions represents options for GetTrendingTopicPosts
type TrendingPostsOptions struct {
	PostType TrendingPostType `json:"trending_post_type,omitempty"`
	Limit    int              `json:"limit,omitempty"`
	Before   string           `json:"before,omitempty"`
	After    string           `json:"after,omitempty"`
	// Fields lists the post fields to request. Empty requests TrendingPostFields.
	// The endpoint rejects reply, owner, children and insights fields.
	Fields []string `json:"fields,omitempty"`
}

// OEmbedTheme is the display mode of an embedded post or profile
type OEmbedTheme string

const (
	// OEmbedThemeLight always renders the embed in light mode (the API default)
	OEmbedThemeLight OEmbedTheme = "light"
	// OEmbedThemeDark always renders the embed in dark mode
	OEmbedThemeDark OEmbedTheme = "dark"
	// OEmbedThemeAuto follows the viewer's appearance setting
	OEmbedThemeAuto OEmbedTheme = "auto"
)

// OEmbedOptions represents options for GetOEmbed
type OEmbedOptions struct {
	MaxWidth int         `json:"maxwidth,omitempty"` // 320 to 658 pixels; zero leaves it to the API
	Theme    OEmbedTheme `json:"theme,omitempty"`
}

// OEmbedResponse is the embed code and metadata of a Threads post or profile.
type OEmbedResponse struct {
	HTML         string `json:"html"`
	ProviderName string `json:"provider_name"`
	ProviderURL  string `json:"provider_url"`
	Type         string `json:"type"`
	Version      string `json:"version"`
	Width        int    `json:"width"`
}

// PublishingLimits represents current API quota usage and limits for various operations.
// This helps track how many posts, replies, and other actions you can still perform
// within the rate limit window. Check these before performing bulk operations.
type PublishingLimits struct {
	QuotaUsage               int         `json:"quota_usage"`
	Config                   QuotaConfig `json:"config"`
	ReplyQuotaUsage          int         `json:"reply_quota_usage"`
	ReplyConfig              QuotaConfig `json:"reply_config"`
	DeleteQuotaUsage         int         `json:"delete_quota_usage"`
	DeleteConfig             QuotaConfig `json:"delete_config"`
	LocationSearchQuotaUsage int         `json:"location_search_quota_usage"`
	LocationSearchConfig     QuotaConfig `json:"location_search_config"`
	SearchQuotaUsage         int         `json:"search_quota_usage"` // Always 0: the API does not return it
	SearchConfig             QuotaConfig `json:"search_config"`      // Always empty, like SearchQuotaUsage
}

// QuotaConfig represents quota configuration for a specific operation type.
// QuotaTotal is the maximum allowed operations, QuotaDuration is the time window
// in seconds during which the quota applies.
//
// Rate limit defaults per the API documentation:
//   - Posts: 250 per 24 hours
//   - Replies: 1000 per 24 hours
//   - Deletes: 100 per 24 hours
//   - Search: 2200 per 24 hours
//   - Location search: 500 per 24 hours
//
// Additionally, API calls are subject to a rate limit calculated as
// 4800 × Number of Impressions (minimum 10 impressions), with separate
// CPU-time based limits.
type QuotaConfig struct {
	QuotaTotal    int `json:"quota_total"`
	QuotaDuration int `json:"quota_duration"`
}

// PollAttachment represents poll options when creating a post with a poll.
// Polls must have at least options A and B. Options C and D are optional.
// Polls automatically expire after 24 hours.
type PollAttachment struct {
	OptionA string `json:"option_a"`
	OptionB string `json:"option_b"`
	OptionC string `json:"option_c,omitempty"`
	OptionD string `json:"option_d,omitempty"`
}

// PollResult represents poll results and voting statistics when retrieving posts with polls.
// Contains the poll options and their vote percentages. The ExpirationTimestamp
// indicates when the poll closes (typically 24 hours after creation).
// TotalVotes shows the total number of votes cast in the poll.
type PollResult struct {
	OptionA                string  `json:"option_a"`
	OptionB                string  `json:"option_b"`
	OptionC                string  `json:"option_c,omitempty"`
	OptionD                string  `json:"option_d,omitempty"`
	OptionAVotesPercentage float64 `json:"option_a_votes_percentage"`
	OptionBVotesPercentage float64 `json:"option_b_votes_percentage"`
	OptionCVotesPercentage float64 `json:"option_c_votes_percentage,omitempty"`
	OptionDVotesPercentage float64 `json:"option_d_votes_percentage,omitempty"`
	TotalVotes             int     `json:"total_votes"`
	ExpirationTimestamp    Time    `json:"expiration_timestamp"`
}

// Location represents a geographic location that can be tagged in posts.
// Use SearchLocations to find location IDs, then include the ID when creating posts.
// Requires threads_location_tagging scope.
type Location struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Address    string  `json:"address,omitempty"`
	City       string  `json:"city,omitempty"`
	Country    string  `json:"country,omitempty"`
	Latitude   float64 `json:"latitude,omitempty"`
	Longitude  float64 `json:"longitude,omitempty"`
	PostalCode string  `json:"postal_code,omitempty"`
}

// UnmarshalJSON accepts a location object, and the {"data": [...]} list that
// posts wrap theirs in.
func (l *Location) UnmarshalJSON(data []byte) error {
	type plain Location
	var wrapped struct {
		plain
		Data []plain `json:"data"`
	}
	if err := json.Unmarshal(data, &wrapped); err != nil {
		return err
	}
	*l = Location(wrapped.plain)
	if len(wrapped.Data) > 0 {
		*l = Location(wrapped.Data[0])
	}
	return nil
}

// LocationSearchResponse represents the response from location search endpoint.
// Contains an array of Location objects matching the search query.
// Use the location IDs from this response when creating location-tagged posts.
type LocationSearchResponse struct {
	Data []Location `json:"data"`
}

// RepostContent represents the content required to create a repost.
// A repost shares another user's post to your profile without modifications.
// Only the original post ID is required.
type RepostContent struct {
	PostID string `json:"post_id"`
}

// PostOwner represents the owner of a post (only available on top-level posts you own)
type PostOwner struct {
	ID string `json:"id"`
}

// ChildrenData represents the children structure for carousel posts
type ChildrenData struct {
	Data []ChildPost `json:"data"`
}

// ChildPost represents a child post in a carousel
type ChildPost struct {
	ID string `json:"id"`
}

// ContainerStatus represents the status of a media container
// Used to check processing status before publishing posts
type ContainerStatus struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	ErrorMessage string `json:"error_message,omitempty"`
}

// TextEntity represents a spoiler entity within text content
// Used to mark specific ranges of text as spoilers using offset and length
type TextEntity struct {
	EntityType string `json:"entity_type"` // "SPOILER" or "spoiler"
	Offset     int    `json:"offset"`      // Starting position of the spoiler (0-indexed)
	Length     int    `json:"length"`      // Length of the spoiler text from offset
}

// TextEntitiesResponse wraps text entities as returned by the API.
// The API returns text_entities as {"data": [...]} rather than a flat array.
type TextEntitiesResponse struct {
	Data []TextEntity `json:"data"`
}

// TextAttachment represents a text attachment with optional styling
// Text attachments allow up to 10,000 characters of long-form content
// Can only be used with TEXT-only posts (not with polls or other media)
type TextAttachment struct {
	Plaintext           string            `json:"plaintext"`                        // Required: The text content (max 10K chars)
	LinkAttachmentURL   string            `json:"link_attachment_url,omitempty"`    // Optional: URL to include
	TextWithStylingInfo []TextStylingInfo `json:"text_with_styling_info,omitempty"` // Optional: Styling information
}

// TextStylingInfo represents styling to apply to a range of text in a text attachment
type TextStylingInfo struct {
	Offset      int      `json:"offset"`       // Starting position for styling (0-indexed)
	Length      int      `json:"length"`       // Length of text to style from offset
	StylingInfo []string `json:"styling_info"` // Array of styles: "bold", "italic", "highlight", "underline", "strikethrough"
}

// GIFProvider represents supported GIF providers
type GIFProvider string

const (
	// GIFProviderTenor is the Tenor GIF provider.
	//
	// Deprecated: Threads dropped Tenor on March 31, 2026. Use GIFProviderGiphy instead.
	GIFProviderTenor GIFProvider = "TENOR"
	// GIFProviderGiphy is the GIPHY GIF provider
	GIFProviderGiphy GIFProvider = "GIPHY"
)

// GIFAttachment represents a GIF attachment for text posts
// GIFs can only be attached to text-only posts (not image, video, or carousel posts)
// GIPHY is the only provider Threads supports
type GIFAttachment struct {
	// GIFID is the ID of the GIF from the provider's API response
	GIFID string `json:"gif_id"`
	// Provider is the GIF provider, GIFProviderGiphy
	Provider GIFProvider `json:"provider"`
}
