# Threads API Go Client

[![Go Reference](https://pkg.go.dev/badge/github.com/tirthpatell/threads-go.svg)](https://pkg.go.dev/github.com/tirthpatell/threads-go)
[![Go Report Card](https://goreportcard.com/badge/github.com/tirthpatell/threads-go)](https://goreportcard.com/report/github.com/tirthpatell/threads-go)
[![CI](https://github.com/tirthpatell/threads-go/actions/workflows/ci.yml/badge.svg)](https://github.com/tirthpatell/threads-go/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/tirthpatell/threads-go/graph/badge.svg?token=EVELT5MO1A)](https://codecov.io/gh/tirthpatell/threads-go)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Coverage](https://img.shields.io/endpoint?url=https://gist.githubusercontent.com/tirthpatell/2c608589294aed9aa900256daeec0fd4/raw/coverage.json)](https://github.com/tirthpatell/threads-go/actions)

Unofficial, production-ready Go client for the [Threads API](https://developers.facebook.com/documentation/threads) with complete endpoint coverage, OAuth 2.0 authentication, rate limiting, and comprehensive error handling. Not affiliated with or endorsed by Meta.

Requires Go 1.21+. Tested on Go 1.21 to 1.27.

## Features

- Complete API coverage (posts, users, replies, insights, locations, search, trending topics, embeds)
- GIF attachments (GIPHY), ghost posts, reply approvals, and AI-generated content labels
- Fluent `ContainerBuilder` for advanced post creation
- OAuth 2.0 flow and existing token support
- Intelligent rate limiting with exponential backoff
- Type-safe error handling with transient error detection
- Thread-safe concurrent usage
- Comprehensive test coverage

## Installation

```bash
go get github.com/tirthpatell/threads-go
```

## Quick Start

### With Existing Token

```go
client, err := threads.NewClientWithToken("your-access-token", &threads.Config{
    ClientID:     "your-client-id",
    ClientSecret: "your-client-secret",
    RedirectURI:  "https://yourapp.com/callback",
})

// Create a post
post, err := client.CreateTextPost(context.Background(), &threads.TextPostContent{
    Text: "Hello Threads!",
})
```

### OAuth Flow

```go
config := &threads.Config{
    ClientID:     "your-client-id",
    ClientSecret: "your-client-secret",
    RedirectURI:  "https://yourapp.com/callback",
    Scopes:       []string{"threads_basic", "threads_content_publish"},
}

client, err := threads.NewClient(config)

// Get authorization URL. Persist state in the user's session (signed cookie,
// server-side session, etc.) — it MUST be compared against the state query
// parameter on the OAuth callback to prevent CSRF / authorization-code
// fixation (RFC 6749 §10.12, OAuth 2.0 Security BCP §4.7).
authURL, state, err := client.GetAuthURL(config.Scopes)
if err != nil {
    log.Fatal(err)
}
// Redirect user to authURL; on the callback, read ?code=... and ?state=...

// Exchange authorization code for token. The client refuses the exchange if
// the expected state does not match the state echoed on the callback
// (constant-time compare).
ctx := context.Background()
err = client.ExchangeCodeForToken(ctx, "auth-code-from-callback", state, receivedState)
err = client.GetLongLivedToken(ctx) // Convert to long-lived token
```

The first token lasts one hour, a long-lived one 60 days. The client refreshes a long-lived token on its own when a request finds it within an hour of expiring. An expired token cannot be refreshed, so call `RefreshToken` yourself (at most once a day) if your app can stay idle that long, and set `Config.TokenStorage` to keep the token across restarts.

### App Access Tokens

For APIs that require app-level auth instead of user tokens. `GetTrendingTopics` and `GetTrendingTopicPosts` already use the app token on their own.

```go
// Full API call (server-side only — exposes app secret)
tokenResp, err := client.GetAppAccessToken(ctx)

// Or use the shorthand format (no API call needed)
shorthand := client.GetAppAccessTokenShorthand() // "TH|<APP_ID>|<APP_SECRET>"
```

### Environment Variables

```bash
export THREADS_CLIENT_ID="your-client-id"
export THREADS_CLIENT_SECRET="your-client-secret"
export THREADS_REDIRECT_URI="https://yourapp.com/callback"
```

```go
client, err := threads.NewClientFromEnv() // no token yet: run the OAuth flow
```

Or with a token from a variable of your own:

```go
config, err := threads.NewConfigFromEnv()
if err != nil {
    log.Fatal(err)
}
client, err := threads.NewClientWithToken(os.Getenv("THREADS_ACCESS_TOKEN"), config)
```

## Available Scopes

- `threads_basic` - Basic profile access
- `threads_content_publish` - Create and publish posts  
- `threads_manage_insights` - Access analytics data
- `threads_manage_replies` - Manage replies and conversations
- `threads_read_replies` - Read replies to posts
- `threads_manage_mentions` - Read posts that mention the user
- `threads_keyword_search` - Search functionality
- `threads_delete` - Delete posts
- `threads_location_tagging` - Location services
- `threads_profile_discovery` - Public profiles and their posts
- `threads_share_to_instagram` - Share posts to Instagram Stories

## API Usage

Every method sends its requests with the context you pass in. Cancelling the context or reaching its deadline stops the request.

### Posts

```go
// Create different post types
textPost, err := client.CreateTextPost(ctx, &threads.TextPostContent{
    Text: "Hello Threads!",
})

imagePost, err := client.CreateImagePost(ctx, &threads.ImagePostContent{
    Text: "Check this out!",
    ImageURL: "https://example.com/image.jpg",
})

// Get posts
post, err := client.GetPost(ctx, threads.PostID("123"))
post, err = client.GetPostFields(ctx, threads.PostID("123"), []string{"id", "text"}) // only some fields
posts, err := client.GetUserPosts(ctx, threads.UserID("456"), &threads.PaginationOptions{Limit: 25})

// Delete post
deletedID, err := client.DeletePost(ctx, threads.PostID("123"))
```

### Users & Profiles

```go
// Get user info
me, err := client.GetMe(ctx)
user, err := client.GetUser(ctx, threads.UserID("123"))

// Public profiles
publicUser, err := client.LookupPublicProfile(ctx, "@username")
posts, err := client.GetPublicProfilePosts(ctx, "username", nil)
```

### Replies & Conversations

```go
// Reply to posts
reply, err := client.ReplyToPost(ctx, threads.PostID("123"), &threads.PostContent{
    Text: "Great post!",
})

// Reply with media
reply, err = client.CreateImagePost(ctx, &threads.ImagePostContent{
    ImageURL: "https://example.com/image.jpg",
    ReplyTo:  "123",
})

// Get replies
replies, err := client.GetReplies(ctx, threads.PostID("123"), &threads.RepliesOptions{Limit: 50})

// Manage visibility
err = client.HideReply(ctx, threads.PostID("456"))
```

### Insights & Analytics

```go
// Post insights
postInsights, err := client.GetPostInsights(ctx, threads.PostID("123"), []string{"views", "likes"})

// Account insights. Without Since and Until, Meta reports yesterday and today
since := time.Now().AddDate(0, 0, -30)
until := time.Now()
accountInsights, err := client.GetAccountInsightsWithOptions(ctx, threads.UserID("456"), &threads.AccountInsightsOptions{
    Metrics: []threads.AccountInsightMetric{threads.AccountInsightViews, threads.AccountInsightLikes},
    Since:   &since,
    Until:   &until,
})

// Followers by country, city, age or gender (needs at least 100 followers)
demographics, err := client.GetAccountInsightsWithOptions(ctx, threads.UserID("456"), &threads.AccountInsightsOptions{
    Metrics:   []threads.AccountInsightMetric{threads.AccountInsightFollowerDemographics},
    Breakdown: string(threads.BreakdownCountry),
})
```

Post insights have their numbers in `Values`. For account insights it depends on the metric: `Values` for a series such as `views`, `TotalValue.Value` for totals such as `likes`, `LinkTotalValues` for `clicks`, and `TotalValue.Breakdowns` for `follower_demographics`.

### Search & Locations

```go
// Search posts by keyword
results, err := client.KeywordSearch(ctx, "golang", &threads.SearchOptions{Limit: 25})

// Search posts filtered by media type
imageResults, err := client.KeywordSearch(ctx, "nature", &threads.SearchOptions{
    MediaType: threads.MediaTypeImage,  // Filter for IMAGE posts only (TEXT, IMAGE, or VIDEO)
    Limit: 25,
})

// Search posts by topic tag
tagResults, err := client.KeywordSearch(ctx, "technology", &threads.SearchOptions{
    SearchMode: threads.SearchModeTag,
    Limit: 25,
})

// Location search
locations, err := client.SearchLocations(ctx, "New York", nil, nil)
```

### Trending Topics

Uses the app access token, so no user token is needed.

```go
// Topics trending in a country (two-letter code; see Meta's docs for the supported countries)
topics, err := client.GetTrendingTopics(ctx, "US")

// Top or recent posts of a trend (needs advanced access to the Threads Trending Topics feature)
posts, err := client.GetTrendingTopicPosts(ctx, topics.Trends[0].TrendID, &threads.TrendingPostsOptions{
    PostType: threads.TrendingPostTypeTop,
})
```

### Embeds (oEmbed)

Works for public posts (permalink or share link) and profiles. No access token is needed.

```go
embed, err := client.GetOEmbed(ctx, "https://www.threads.com/@meta/post/DDzbnVKx57R", &threads.OEmbedOptions{
    MaxWidth: 400,                    // 320 to 658 pixels
    Theme:    threads.OEmbedThemeAuto, // light (default), dark or auto
})
fmt.Println(embed.HTML)
```

### GIF Posts

```go
// Create a post with a GIF attachment (GIPHY)
gifPost, err := client.CreateTextPost(ctx, &threads.TextPostContent{
    Text: "Check out this GIF!",
    GIFAttachment: &threads.GIFAttachment{
        GIFID:    "giphy-gif-id",
        Provider: threads.GIFProviderGiphy,
    },
})
```

> Threads dropped Tenor on March 31, 2026; GIPHY is the only provider.

### Ghost Posts

```go
// Create a ghost post (auto-expiring)
ghost, err := client.CreateTextPost(ctx, &threads.TextPostContent{
    Text:        "This will disappear!",
    IsGhostPost: true,
})

// Retrieve a user's ghost posts
ghosts, err := client.GetUserGhostPosts(ctx, userID, nil)
```

### AI-Generated Content Label

```go
// Show the "AI info" label on the published post.
// Supported on text, image, video, and carousel posts.
post, err := client.CreateImagePost(ctx, &threads.ImagePostContent{
    ImageURL:     "https://example.com/generated.jpg",
    IsMadeWithAI: true,
})
```

> For carousels, set `IsMadeWithAI` on `CarouselPostContent` (the parent), not on individual items.

### Share to Instagram Stories

```go
post, err := client.CreateTextPost(ctx, &threads.TextPostContent{
    Text:             "Also on my Story!",
    ShareToInstagram: true, // needs the threads_share_to_instagram scope and a linked account
})
fmt.Println(post.ShareToInstagramStatus) // "SUCCESS", "FAILED" or empty if unknown
```

### Reply Approvals

```go
// Approve or ignore pending replies
err = client.ApprovePendingReply(ctx, threads.PostID("reply-id"))
err = client.IgnorePendingReply(ctx, threads.PostID("reply-id"))
```

### Containers

Threads publishes in two steps: create a container, then publish it. The `Create*Post` methods do both. To do them apart, for example to prepare a post and publish it later (within 24 hours), build the container yourself:

```go
builder := threads.NewContainerBuilder().
    SetMediaType("TEXT").
    SetText("Hello from the builder!").
    SetReplyControl(threads.ReplyControlFollowersOnly).
    SetTopicTag("golang")

containerID, err := client.CreateContainer(ctx, builder.Build())
// ...
post, err := client.PublishContainer(ctx, containerID)
```

### Pagination & Iterators

For large datasets, use iterators to automatically handle pagination:

```go
// Posts iterator
userID := threads.ConvertToUserID("user_id")
iterator := threads.NewPostIterator(client, userID, &threads.PostsOptions{
    Limit: 25,
})

for iterator.HasNext() {
    response, err := iterator.Next(ctx)
    if err != nil {
        log.Fatal(err)
    }
    
    for _, post := range response.Data {
        fmt.Printf("Post: %s\n", post.Text)
    }
}

// Replies iterator
replyIterator := threads.NewReplyIterator(client, threads.PostID("123"), &threads.RepliesOptions{
    Limit: 50,
})

// Search iterator
searchIterator := threads.NewSearchIterator(client, "golang", "keyword", &threads.SearchOptions{
    Limit: 25,
})

// Or collect all remaining results at once
allReplies, err := replyIterator.Collect(ctx)
allResults, err := searchIterator.Collect(ctx)
```

To fetch fewer fields per post, set `PostsOptions.Fields`, for example `[]string{"id", "permalink", "timestamp"}`. An empty list requests the default set. `GetUserPostsWithOptions`, `GetUserMentions`, `GetPublicProfilePosts` and `GetUserReplies` accept it. `SearchOptions`, `RepliesOptions` and `PendingRepliesOptions` have the same `Fields`.

## Configuration

```go
config := &threads.Config{
    ClientID:     "your-client-id",
    ClientSecret: "your-client-secret",
    RedirectURI:  "https://yourapp.com/callback",
    Scopes:       []string{"threads_basic", "threads_content_publish"},
    HTTPTimeout:  30 * time.Second,
}
```

To send requests through your own transport, such as a per-account proxy, set `HTTPClient`. The library uses it as given for every request, including the token endpoints. `HTTPTimeout` does not apply to it, so set the client's own `Timeout` if you need one.

```go
config.HTTPClient = &http.Client{
    Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
    Timeout:   30 * time.Second,
}
```

Optional settings for publishing:

```go
config.ContainerPollInterval = 250 * time.Millisecond // default: 1 second
config.ContainerPollTimeout = 5 * time.Minute         // default: 30 seconds
config.SkipPostFetch = true                           // default: false
```

Before publishing, the client checks the new container's status until it is ready, once a second for about 30 seconds. Long videos take more time than that: raise `ContainerPollTimeout`, which also allows intervals up to a minute. Image and text containers are often ready in less than a second, so a shorter `ContainerPollInterval` (between 100 ms and 1 second) publishes those posts sooner, at the cost of a few more status requests. After publishing, the methods fetch the new post with `GetPost` and return it; with `SkipPostFetch` they skip that request and return a `Post` with only the ID (and `ShareToInstagramStatus`).

Failed requests are retried 3 times. `config.RetryConfig = &threads.RetryConfig{}` turns that off.

For custom logging and token storage, see the [GoDoc documentation](https://pkg.go.dev/github.com/tirthpatell/threads-go).

## Error Handling

Errors can be wrapped, so match them with `errors.As` or the `Is...` helpers, not with a type assertion:

```go
var (
    fetchErr     *threads.PostFetchError
    publishErr   *threads.PublishError
    rateLimitErr *threads.RateLimitError
    validErr     *threads.ValidationError
)
switch {
case errors.As(err, &fetchErr):
    // The post is live, only reading it back failed: do not publish it again
    log.Printf("published as %s", fetchErr.PostID)
case errors.As(err, &publishErr):
    // Publishing failed or was interrupted. Try again with the same container:
    // if the post is live after all, this returns it instead of posting twice.
    // (If errors.As finds a RateLimitError too, wait for its RetryAfter first.)
    post, err = client.PublishContainer(newCtx, threads.ContainerID(publishErr.ContainerID))
case threads.IsAuthenticationError(err):
    // Handle authentication issues
case errors.As(err, &rateLimitErr):
    // RetryAfter is 0 when the API does not say how long to wait
    log.Printf("rate limited, retry after %s", rateLimitErr.RetryAfter)
case errors.As(err, &validErr):
    log.Printf("invalid %s: %v", validErr.Field, err)
case threads.IsTransientError(err):
    // Safe to retry — transient API error
}
```

| Error | Meaning |
| --- | --- |
| `AuthenticationError` | Missing, invalid or expired token, or a missing permission |
| `RateLimitError` | HTTP 429, or one of Meta's throttling codes (4, 17, 32, 613) |
| `ValidationError` | Input refused by the client or the API |
| `NetworkError` | No complete response; `Temporary` says whether a retry can help |
| `APIError` | Any other error response |
| `ContainerError` | Threads failed to process a container or let it expire; publishing it again cannot succeed |
| `ContainerTimeoutError` | A container was not ready in time; check it with `GetContainerStatus` and publish it with `PublishContainer` |
| `PublishError` | Publishing a container failed or was interrupted; wraps the reason. To try again, call `PublishContainer` with its `ContainerID` |
| `PostFetchError` | A post was published but could not be read back; `PostID` has its ID |

If Meta sends an explanation for the end user, it is in `UserTitle` and `UserMessage`.

## Testing

```bash
go test ./...
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for guidelines.

## Official Documentation

- [Meta Threads API Documentation](https://developers.facebook.com/documentation/threads)
- [Threads API Reference](https://developers.facebook.com/documentation/threads/reference)
- [Authentication Guide](https://developers.facebook.com/documentation/threads/get-started/get-access-tokens-and-permissions)
- [Changelog](https://developers.facebook.com/documentation/threads/changelog)

## License

MIT License - see [LICENSE](LICENSE) file for details.
