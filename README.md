# Threads API Go Client

[![Go Reference](https://pkg.go.dev/badge/github.com/tirthpatell/threads-go.svg)](https://pkg.go.dev/github.com/tirthpatell/threads-go)
[![Go Report Card](https://goreportcard.com/badge/github.com/tirthpatell/threads-go)](https://goreportcard.com/report/github.com/tirthpatell/threads-go)
[![CI](https://github.com/tirthpatell/threads-go/actions/workflows/ci.yml/badge.svg)](https://github.com/tirthpatell/threads-go/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/tirthpatell/threads-go/graph/badge.svg?token=EVELT5MO1A)](https://codecov.io/gh/tirthpatell/threads-go)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Coverage](https://img.shields.io/endpoint?url=https://gist.githubusercontent.com/tirthpatell/2c608589294aed9aa900256daeec0fd4/raw/coverage.json)](https://github.com/tirthpatell/threads-go/actions)

Unofficial, production-ready Go client for the [Threads API](https://developers.facebook.com/docs/threads) with complete endpoint coverage, OAuth 2.0 authentication, rate limiting, and comprehensive error handling. Not affiliated with or endorsed by Meta.

Requires Go 1.21+. Tested on Go 1.21-1.24.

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
    RedirectURI:  "your-redirect-uri",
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
    RedirectURI:  "your-redirect-uri",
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
export THREADS_REDIRECT_URI="your-redirect-uri"
export THREADS_ACCESS_TOKEN="your-access-token"  # optional
```

```go
client, err := threads.NewClientFromEnv()
```

## Available Scopes

- `threads_basic` - Basic profile access
- `threads_content_publish` - Create and publish posts  
- `threads_manage_insights` - Access analytics data
- `threads_manage_replies` - Manage replies and conversations
- `threads_read_replies` - Read replies to posts
- `threads_keyword_search` - Search functionality
- `threads_delete` - Delete posts
- `threads_location_tagging` - Location services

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

// Get replies
replies, err := client.GetReplies(ctx, threads.PostID("123"), &threads.RepliesOptions{Limit: 50})

// Manage visibility
err = client.HideReply(ctx, threads.PostID("456"))
```

### Insights & Analytics

```go
// Post insights
insights, err := client.GetPostInsights(ctx, threads.PostID("123"), []string{"views", "likes"})

// Account insights  
insights, err := client.GetAccountInsights(ctx, threads.UserID("456"), []string{"views"}, "lifetime")
```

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
tagResults, err := client.KeywordSearch(ctx, "#technology", &threads.SearchOptions{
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

> Note: Tenor support is deprecated and will be sunset on March 31, 2026. Use GIPHY instead.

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

### Reply Approvals

```go
// Approve or ignore pending replies
err = client.ApprovePendingReply(ctx, threads.PostID("reply-id"))
err = client.IgnorePendingReply(ctx, threads.PostID("reply-id"))
```

### Container Builder

For advanced post creation, use the fluent `ContainerBuilder`:

```go
builder := threads.NewContainerBuilder().
    SetMediaType("TEXT").
    SetText("Hello from the builder!").
    SetReplyControl(threads.ReplyControlFollowersOnly).
    SetTopicTag("golang").
    SetLocationID("location-id")
params := builder.Build()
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

// Collect all results at once
allPosts, err := iterator.Collect(ctx)
```

To fetch fewer fields per post, set `PostsOptions.Fields`, for example `[]string{"id", "permalink", "timestamp"}`. An empty list requests the default set. `GetUserPostsWithOptions`, `GetUserMentions`, `GetPublicProfilePosts` and `GetUserReplies` accept it.

## Configuration

```go
config := &threads.Config{
    ClientID:     "your-client-id",
    ClientSecret: "your-client-secret",
    RedirectURI:  "https://yourapp.com/callback",
    Scopes:       []string{"threads_basic", "threads_content_publish"},
    HTTPTimeout:  30 * time.Second,
    Debug:        false,
}
```

To send requests through your own transport, such as a per-account proxy, set `HTTPClient`. The library uses it as given for every request, including the token endpoints. `HTTPTimeout` does not apply to it, so set the client's own `Timeout` if you need one.

```go
config.HTTPClient = &http.Client{
    Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
    Timeout:   30 * time.Second,
}
```

Two optional settings shorten the time a post takes. Both are off by default.

```go
config.ContainerPollInterval = 250 * time.Millisecond // default: 1 second
config.SkipPostFetch = true                           // default: false
```

Before publishing, the `Create*Post` methods check the new container's status until it is ready, once a second for about 30 seconds. Image and text containers are often ready in less than a second, so a shorter `ContainerPollInterval` (between 100 ms and 1 second) publishes those posts sooner, at the cost of a few more status requests. After publishing, the methods fetch the new post with `GetPost` and return it; with `SkipPostFetch` they return a `Post` holding only the ID and skip that request.

For advanced configuration including retry logic, custom logging, and token storage, see the [GoDoc documentation](https://pkg.go.dev/github.com/tirthpatell/threads-go).

## Error Handling

The client provides typed errors for different scenarios:

```go
switch {
case threads.IsAuthenticationError(err):
    // Handle authentication issues
case threads.IsRateLimitError(err):
    rateLimitErr := err.(*threads.RateLimitError)
    time.Sleep(rateLimitErr.RetryAfter)
case threads.IsValidationError(err):
    validationErr := err.(*threads.ValidationError)
    log.Printf("Invalid %s: %s", validationErr.Field, err.Error())
case threads.IsTransientError(err):
    // Safe to retry — transient API error
}
```

Error types: `AuthenticationError`, `RateLimitError`, `ValidationError`, `NetworkError`, `APIError`, `ContainerError`. A `ContainerError` means Threads failed to process a media container or let it expire, so publishing it again cannot succeed.

## Testing

```bash
go test ./...
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for guidelines.

## Official Documentation

- [Meta Threads API Documentation](https://developers.facebook.com/docs/threads)
- [Threads API Reference](https://developers.facebook.com/docs/threads/reference)
- [Authentication Guide](https://developers.facebook.com/docs/threads/getting-started)

## License

MIT License - see [LICENSE](LICENSE) file for details.
