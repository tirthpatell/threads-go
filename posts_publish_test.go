package threads

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	createRoute  = "POST /12345/threads"
	publishRoute = "POST /12345/threads_publish"

	code10 = `{"error":{"message":"Application does not have permission for this action","code":10}}`
)

// publishAPI answers a publishing flow that works; override replaces routes.
func publishAPI(override map[string][]apiResponse) *fakeAPI {
	routes := map[string][]apiResponse{
		createRoute:  {{200, `{"id":"c1"}`}},
		"GET /c1":    {{200, `{"id":"c1","status":"FINISHED"}`}},
		publishRoute: {{200, `{"id":"p1"}`}},
		"GET /p1":    {{200, `{"id":"p1","permalink":"https://www.threads.com/p/1"}`}},
	}
	for route, answers := range override {
		routes[route] = answers
	}
	return &fakeAPI{routes: routes}
}

func createReplyTo9(c *Client) (*Post, error) {
	return c.CreateReply(context.Background(), &PostContent{Text: "hi", ReplyTo: "9"})
}

// TestAutoPublish_UnknownOutcomeIsNotRetried: with auto_publish_text one request
// is one post, so a retry after a server error can publish a second one.
func TestAutoPublish_UnknownOutcomeIsNotRetried(t *testing.T) {
	tests := []struct {
		name   string
		status int
		want   int
	}{
		{"server error", 500, 1},
		{"rate limit", 429, 4}, // Refused, so nothing was published
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := publishAPI(map[string][]apiResponse{createRoute: {{tt.status, `{"error":{"message":"x","code":2}}`}}})
			_, err := createTextDirectly(testClient(t, api))
			if err == nil {
				t.Fatal("expected an error")
			}
			if got := api.count(createRoute); got != tt.want {
				t.Errorf("requests = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestPublish_LivePostIsRecovered: the API reports a failure, but the container
// was published. Publishing it again returns the ID of the existing post.
func TestPublish_LivePostIsRecovered(t *testing.T) {
	published := []apiResponse{{200, `{"id":"c1","status":"FINISHED"}`}, {200, `{"id":"c1","status":"PUBLISHED"}`}}
	serverErrors := []apiResponse{{500, `{}`}, {500, `{}`}, {500, `{}`}, {500, `{}`}, {200, `{"id":"p1"}`}}
	tests := []struct {
		name    string
		create  func(*Client) (*Post, error)
		publish []apiResponse
	}{
		{"image without text, code 10", createImage, []apiResponse{{500, code10}, {200, `{"id":"p1"}`}}},
		{"reply, code 10", createReplyTo9, []apiResponse{{500, code10}, {200, `{"id":"p1"}`}}},
		{"server errors until the retries end", createImage, serverErrors},
		{"success without an ID", createImage, []apiResponse{{200, `{}`}, {200, `{"id":"p1"}`}}},
		{"success without JSON", createImage, []apiResponse{{200, `<html>`}, {200, `{"id":"p1"}`}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := publishAPI(map[string][]apiResponse{"GET /c1": published, publishRoute: tt.publish})
			post, err := tt.create(testClient(t, api))
			if err != nil {
				t.Fatal(err)
			}
			if post.ID != "p1" || post.Permalink == "" {
				t.Errorf("post = %+v, want the fetched p1", post)
			}
			if got := api.count("GET /12345/threads"); got != 0 {
				t.Errorf("searched the user's posts %d times, want 0", got)
			}
		})
	}
}

// TestPublish_StatusCheckFails: the server is still failing when the container
// is checked. The checks go on, and if none gets an answer, nothing may suggest
// that posting again is safe.
func TestPublish_StatusCheckFails(t *testing.T) {
	ready, down := apiResponse{200, `{"id":"c1","status":"FINISHED"}`}, apiResponse{500, `{"error":{"message":"down","code":2,"is_transient":true}}`}
	t.Run("once", func(t *testing.T) {
		api := publishAPI(map[string][]apiResponse{
			"GET /c1":    {ready, down, {200, `{"id":"c1","status":"PUBLISHED"}`}},
			publishRoute: {down, {200, `{"id":"p1"}`}},
		})
		client := testClient(t, api)
		disableRetries(client)
		if post, err := createImage(client); err != nil || post.ID != "p1" {
			t.Errorf("post = %+v, err = %v; want p1", post, err)
		}
	})
	t.Run("every time", func(t *testing.T) {
		api := publishAPI(map[string][]apiResponse{"GET /c1": {ready, down}, publishRoute: {down}})
		_, err := createImage(testClient(t, api))
		var publishErr *PublishError
		if !errors.As(err, &publishErr) || IsTransientError(err) {
			t.Errorf("err = %v, want a PublishError that is not transient", err)
		}
	})
}

func TestPublish_ConnectionDropsAfterPublishing(t *testing.T) {
	var publishes atomic.Int32
	api := publishAPI(map[string][]apiResponse{"GET /c1": {{200, `{"id":"c1","status":"FINISHED"}`}, {200, `{"id":"c1","status":"PUBLISHED"}`}}})
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/12345/threads_publish" && publishes.Add(1) == 1 {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte(`{"id"`))
			return
		}
		api.ServeHTTP(w, r)
	}))

	post, err := createImage(client)
	if err != nil || post.ID != "p1" {
		t.Fatalf("post = %+v, err = %v; want p1", post, err)
	}
}

// TestPublish_FailureIsNotRecovered: the container never leaves FINISHED, so the
// original error comes back. That is no proof that the publish failed, so the
// error must not suggest to create the post anew.
func TestPublish_FailureIsNotRecovered(t *testing.T) {
	api := publishAPI(map[string][]apiResponse{publishRoute: {{503, `{"error":{"message":"down","code":2,"is_transient":true}}`}}})
	client := testClient(t, api)
	disableRetries(client)

	_, err := createImage(client)
	var publishErr *PublishError
	if !errors.As(err, &publishErr) || !strings.Contains(err.Error(), "failed to publish image post") || !strings.Contains(err.Error(), "down") {
		t.Errorf("err = %v, want the publish error", err)
	}
	if IsTransientError(err) {
		t.Error("reported as transient, but the post can still go live")
	}
	if checks, publishes := api.count("GET /c1"), api.count(publishRoute); checks != 1+maxRecoveryStatusPolls || publishes != 1 {
		t.Errorf("status checks = %d, publishes = %d; want %d and 1", checks, publishes, 1+maxRecoveryStatusPolls)
	}
}

// TestPublish_SettlesLate: the publish is still running when its request fails,
// so the container is FINISHED at first.
func TestPublish_SettlesLate(t *testing.T) {
	finished := apiResponse{200, `{"id":"c1","status":"FINISHED"}`}
	api := publishAPI(map[string][]apiResponse{
		"GET /c1":    {finished, finished, finished, {200, `{"id":"c1","status":"PUBLISHED"}`}},
		publishRoute: {{504, ``}, {200, `{"id":"p1"}`}},
	})
	client := testClient(t, api)
	disableRetries(client)
	if post, err := createImage(client); err != nil || post.ID != "p1" {
		t.Errorf("post = %+v, err = %v; want p1", post, err)
	}
}

// TestPublish_ContainerFailed: here nothing can go live any more, so a transient
// error stays transient.
func TestPublish_ContainerFailed(t *testing.T) {
	api := publishAPI(map[string][]apiResponse{
		"GET /c1":    {{200, `{"id":"c1","status":"FINISHED"}`}, {200, `{"id":"c1","status":"ERROR"}`}},
		publishRoute: {{503, `{"error":{"message":"down","code":2,"is_transient":true}}`}},
	})
	if _, err := createImage(testClient(t, api)); !IsTransientError(err) {
		t.Errorf("err = %v, want a transient error", err)
	}
}

func TestPublish_LiveButUnknownPost(t *testing.T) {
	api := publishAPI(map[string][]apiResponse{
		"GET /c1":            {{200, `{"id":"c1","status":"FINISHED"}`}, {200, `{"id":"c1","status":"PUBLISHED"}`}},
		publishRoute:         {{500, `{"error":{"message":"no permission","code":10,"is_transient":true}}`}},
		"GET /12345/threads": {{200, `{"data":[]}`}},
	})
	_, err := createImage(testClient(t, api))
	var fetchErr *PostFetchError
	if !errors.As(err, &fetchErr) || fetchErr.PostID != "" || fetchErr.ContainerID != "c1" {
		t.Fatalf("err = %v, want a PostFetchError for container c1", err)
	}
	if IsTransientError(err) {
		t.Error("reported as transient, but the post is live")
	}
}

// TestPublish_RecoveryEndsHalfway: whatever stops the recovery of a live post,
// the error must say that the post is live, or at least not suggest a retry.
func TestPublish_RecoveryEndsHalfway(t *testing.T) {
	ready := apiResponse{200, `{"id":"c1","status":"FINISHED"}`}
	published := []apiResponse{ready, {200, `{"id":"c1","status":"PUBLISHED"}`}}
	transient := apiResponse{500, `{"error":{"message":"down","code":2,"is_transient":true}}`}
	publishContainer := func(c *Client) (*Post, error) { return c.PublishContainer(context.Background(), "c1") }
	tests := []struct {
		name       string
		publish    func(*Client) (*Post, error)
		routes     map[string][]apiResponse
		wantPostID string
		wantLive   bool
	}{
		{"recovered, but not readable", createImage, map[string][]apiResponse{
			"GET /c1": published, publishRoute: {{500, code10}, {200, `{"id":"p1"}`}}, "GET /p1": {transient},
		}, "p1", true},
		{"nothing to search for", publishContainer, map[string][]apiResponse{
			"GET /c1": published, publishRoute: {{500, code10}},
		}, "", true},
		{"search fails", createImage, map[string][]apiResponse{
			"GET /c1": published, publishRoute: {{500, code10}}, "GET /12345/threads": {transient},
		}, "", true},
		{"still in progress", createImage, map[string][]apiResponse{
			"GET /c1": {ready, {200, `{"id":"c1","status":"IN_PROGRESS"}`}}, publishRoute: {transient},
		}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.publish(testClient(t, publishAPI(tt.routes)))
			if err == nil || IsTransientError(err) {
				t.Fatalf("err = %v, want an error that is not transient", err)
			}
			var fetchErr *PostFetchError
			if live := errors.As(err, &fetchErr); live != tt.wantLive {
				t.Fatalf("err = %v, PostFetchError = %v, want %v", err, live, tt.wantLive)
			}
			if tt.wantLive && (fetchErr.PostID != tt.wantPostID || fetchErr.ContainerID != "c1") {
				t.Errorf("err = %+v, want post %q of container c1", fetchErr, tt.wantPostID)
			}
		})
	}
}

// TestPublish_ReplyIsFoundAmongReplies: /threads lists no replies, so the last
// resort has to look at /replies too.
func TestPublish_ReplyIsFoundAmongReplies(t *testing.T) {
	api := publishAPI(map[string][]apiResponse{
		"GET /c1":            {{200, `{"id":"c1","status":"FINISHED"}`}, {200, `{"id":"c1","status":"PUBLISHED"}`}},
		publishRoute:         {{500, code10}},
		"GET /12345/threads": {{200, `{"data":[{"id":"post","text":"hi","media_type":"TEXT_POST"}]}`}},
		"GET /12345/replies": {{200, `{"data":[{"id":"reply","text":"hi","media_type":"TEXT_POST","is_reply":true,"replied_to":{"id":"9"}}]}`}},
	})
	post, err := createReplyTo9(testClient(t, api))
	if err != nil || post.ID != "reply" {
		t.Errorf("post = %+v, err = %v; want the reply", post, err)
	}
}

// TestPublishError: PublishContainer can settle a publish that was interrupted,
// for which the caller needs the container's ID.
func TestPublishError(t *testing.T) {
	t.Parallel()
	t.Run("refused", func(t *testing.T) {
		api := publishAPI(map[string][]apiResponse{publishRoute: {{400, `{"error":{"message":"no","code":100}}`}}})
		_, err := createImage(testClient(t, api))
		var publishErr *PublishError
		if !errors.As(err, &publishErr) || publishErr.ContainerID != "c1" || !IsValidationError(err) {
			t.Errorf("err = %v, want a PublishError for c1 with the API's error", err)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		api := publishAPI(nil)
		client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/12345/threads_publish" {
				_ = r.ParseForm()
				<-r.Context().Done()
				return
			}
			api.ServeHTTP(w, r)
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_, err := client.CreateTextPost(ctx, &TextPostContent{Text: "hi"})
		var publishErr *PublishError
		if !errors.As(err, &publishErr) || publishErr.ContainerID != "c1" || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want a PublishError for c1 with the deadline", err)
		}
	})
}

// TestAutoPublish_UnknownOutcomeIsNotTemporary: the flags must not invite the
// caller to do the retry that the client avoids.
func TestAutoPublish_UnknownOutcomeIsNotTemporary(t *testing.T) {
	api := publishAPI(map[string][]apiResponse{createRoute: {{503, `{"error":{"message":"later","code":2,"is_transient":true}}`}}})
	if _, err := createTextDirectly(testClient(t, api)); err == nil || IsTransientError(err) {
		t.Errorf("err = %v, want an error that is not transient", err)
	}

	// Code 10 can come with a post that is live
	api = publishAPI(map[string][]apiResponse{createRoute: {{500, `{"error":{"message":"no permission","code":10,"is_transient":true}}`}}})
	if _, err := createTextDirectly(testClient(t, api)); err == nil || IsTransientError(err) {
		t.Errorf("code 10: err = %v, want an error that is not transient", err)
	}

	config := testClientConfig(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		<-r.Context().Done()
	}))
	config.HTTPTimeout = 50 * time.Millisecond
	_, err := createTextDirectly(testClientWithConfig(t, config))
	var netErr *NetworkError
	if !errors.As(err, &netErr) || netErr.Temporary {
		t.Errorf("err = %#v, want a NetworkError that is not temporary", err)
	}
}

// TestPostFetchError: the post is live but cannot be read back. The error must
// carry its ID and must not look like something to retry.
func TestPostFetchError(t *testing.T) {
	for name, create := range map[string]func(*Client) (*Post, error){
		"image": createImage,
		"text published directly": func(c *Client) (*Post, error) {
			return c.CreateTextPost(context.Background(), &TextPostContent{Text: "hi", AutoPublishText: true})
		},
		"reply": createReplyTo9,
	} {
		t.Run(name, func(t *testing.T) {
			override := map[string][]apiResponse{"GET /p1": {{500, `{"error":{"message":"later","code":2,"is_transient":true}}`}}}
			if name == "text published directly" {
				override[createRoute] = []apiResponse{{200, `{"id":"p1"}`}}
			}
			_, err := create(testClient(t, publishAPI(override)))
			var fetchErr *PostFetchError
			if !errors.As(err, &fetchErr) || fetchErr.PostID != "p1" {
				t.Fatalf("err = %v, want a PostFetchError for p1", err)
			}
			if !IsAPIError(err) {
				t.Error("the cause is not in the chain")
			}
			if IsTransientError(err) {
				t.Error("reported as transient: repeating the call would publish a second post")
			}
			for _, cause := range []error{NewRateLimitError(429, "", "", 0), NewAuthenticationError(403, "", ""), NewNetworkError(0, "", "", true)} {
				err := &PostFetchError{PostID: "p1", Cause: cause}
				if IsRateLimitError(err) || IsAuthenticationError(err) || IsNetworkError(err) {
					t.Errorf("%T: a helper suggests to repeat the call", cause)
				}
			}
		})
	}
}

func TestCreateReply_ChecksContainerInsteadOfWaiting(t *testing.T) {
	api := publishAPI(nil)
	start := time.Now()
	if _, err := createReplyTo9(testClient(t, api)); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %s for a container that was ready at once", took)
	}
	want := []string{createRoute, "GET /c1", publishRoute, "GET /p1"}
	if !reflect.DeepEqual(api.calls, want) {
		t.Errorf("requests = %v, want %v", api.calls, want)
	}
}

func TestCreateReply_FailedContainer(t *testing.T) {
	api := publishAPI(map[string][]apiResponse{"GET /c1": {{200, `{"id":"c1","status":"ERROR","error_message":"UNKNOWN"}`}}})
	if _, err := createReplyTo9(testClient(t, api)); !IsContainerError(err) {
		t.Errorf("err = %v, want a ContainerError", err)
	}
	if got := api.count(publishRoute); got != 0 {
		t.Errorf("published a failed container %d times", got)
	}
}

func TestCreateReply_InvalidContent(t *testing.T) {
	api := publishAPI(nil)
	client := testClient(t, api)
	for name, content := range map[string]*PostContent{
		"no text":  {ReplyTo: "9"},
		"too long": {ReplyTo: "9", Text: strings.Repeat("x", 501)},
		"media":    {ReplyTo: "9", Text: "x", MediaType: MediaTypeImage},
	} {
		if _, err := client.CreateReply(context.Background(), content); !IsValidationError(err) {
			t.Errorf("%s: err = %v, want a ValidationError", name, err)
		}
	}
	if len(api.calls) != 0 {
		t.Errorf("sent %v", api.calls)
	}
}

// TestContentIsNotModified: content that was quoted or used as a reply once must
// stay usable for a plain post.
func TestContentIsNotModified(t *testing.T) {
	client := testClient(t, jsonHandler(400, `{"error":{"message":"x","code":100}}`))
	ctx := context.Background()

	text, image := &TextPostContent{Text: "hi"}, &ImagePostContent{ImageURL: "https://example.com/a.jpg"}
	video := &VideoPostContent{VideoURL: "https://example.com/a.mp4"}
	carousel, reply := &CarouselPostContent{Children: []string{"1", "2"}}, &PostContent{Text: "hi"}
	for _, content := range []interface{}{text, image, video, carousel} {
		_, _ = client.CreateQuotePost(ctx, content, "777")
	}
	_, _ = client.ReplyToPost(ctx, "888", reply)

	if text.QuotedPostID+image.QuotedPostID+video.QuotedPostID+carousel.QuotedPostID != "" {
		t.Error("CreateQuotePost changed the caller's content")
	}
	if reply.ReplyTo != "" {
		t.Error("ReplyToPost changed the caller's content")
	}
}

func TestCreateQuotePost_SendsQuotedID(t *testing.T) {
	api := publishAPI(nil)
	if _, err := testClient(t, api).CreateQuotePost(context.Background(), &TextPostContent{Text: "hi"}, "777"); err != nil {
		t.Fatal(err)
	}
	if got := api.form(createRoute).Get("quote_post_id"); got != "777" {
		t.Errorf("quote_post_id = %q, want 777", got)
	}
}

func TestCreateQuotePost_NilContent(t *testing.T) {
	client := testClient(t, http.NotFoundHandler())
	for _, content := range []interface{}{(*TextPostContent)(nil), (*ImagePostContent)(nil), (*VideoPostContent)(nil), (*CarouselPostContent)(nil)} {
		if _, err := client.CreateQuotePost(context.Background(), content, "1"); !IsValidationError(err) {
			t.Errorf("%T: err = %v, want a ValidationError", content, err)
		}
	}
}

func TestShareToInstagram(t *testing.T) {
	for _, skipFetch := range []bool{false, true} {
		api := publishAPI(map[string][]apiResponse{publishRoute: {{200, `{"id":"p1","crossreshare_to_ig_status":"FAILED"}`}}})
		client := testClient(t, api)
		overrideConfig(client, func(cfg *Config) { cfg.SkipPostFetch = skipFetch })

		post, err := client.CreateTextPost(context.Background(), &TextPostContent{Text: "hi", ShareToInstagram: true, ShareToInstagramDarkMode: true})
		if err != nil {
			t.Fatal(err)
		}
		if post.ShareToInstagramStatus != "FAILED" {
			t.Errorf("skipFetch=%v: status = %q, want FAILED", skipFetch, post.ShareToInstagramStatus)
		}
		var fetchErr *PostFetchError
		_, err = client.fetchPublishedPost(context.Background(), "c1", publishedPost{ID: "gone", ShareToInstagramStatus: "FAILED"})
		if !skipFetch && (!errors.As(err, &fetchErr) || fetchErr.ShareToInstagramStatus != "FAILED") {
			t.Errorf("err = %#v, want it to keep the status", err)
		}
		form := api.form(createRoute)
		if form.Get("crossreshare_to_ig") != "true" || form.Get("crossreshare_to_ig_dark_mode") != "true" {
			t.Errorf("container parameters = %v", form)
		}
	}

	// Dark mode alone does not share
	params := NewContainerBuilder().SetShareToInstagram(false, true).Build()
	if len(params) != 0 {
		t.Errorf("params = %v, want none", params)
	}
}

func TestCreateAndPublishContainer(t *testing.T) {
	api := publishAPI(map[string][]apiResponse{"GET /c1": {{200, `{"id":"c1","status":"PUBLISHED"}`}}})
	client := testClient(t, api)
	ctx := context.Background()

	id, err := client.CreateContainer(ctx, NewContainerBuilder().SetMediaType(MediaTypeText).SetText("hi").Build())
	if err != nil || id != "c1" {
		t.Fatalf("CreateContainer = %q, %v; want c1", id, err)
	}
	if got := api.count(publishRoute); got != 0 {
		t.Errorf("CreateContainer published")
	}
	post, err := client.PublishContainer(ctx, id)
	if err != nil || post.ID != "p1" {
		t.Fatalf("PublishContainer = %+v, %v; want p1", post, err)
	}

	for name, builder := range map[string]*ContainerBuilder{
		"no media type": NewContainerBuilder().SetText("hi"),
		"auto publish":  NewContainerBuilder().SetMediaType(MediaTypeText).SetText("hi").SetAutoPublishText(true),
	} {
		if _, err := client.CreateContainer(ctx, builder.Build()); !IsValidationError(err) {
			t.Errorf("%s: err = %v, want a ValidationError", name, err)
		}
	}
	if _, err := client.PublishContainer(ctx, "../me"); !IsValidationError(err) {
		t.Errorf("err = %v, want a ValidationError", err)
	}
}

func TestContainerPollTimeout(t *testing.T) {
	t.Parallel()
	api := publishAPI(map[string][]apiResponse{"GET /c1": {{200, `{"id":"c1","status":"IN_PROGRESS"}`}}})
	client := testClient(t, api)
	overrideConfig(client, func(cfg *Config) {
		cfg.ContainerPollInterval = 100 * time.Millisecond
		cfg.ContainerPollTimeout = 200 * time.Millisecond
	})

	_, err := createImage(client)
	var timeoutErr *ContainerTimeoutError
	if !errors.As(err, &timeoutErr) || timeoutErr.ContainerID != "c1" || timeoutErr.Attempts != 3 {
		t.Fatalf("err = %v, want a ContainerTimeoutError for c1 after 3 checks, 200 ms apart in all", err)
	}
	if IsContainerError(err) {
		t.Error("a container that is still being processed is not a failed one")
	}
}

func TestConfigValidate_ContainerPollTimeout(t *testing.T) {
	tests := []struct {
		timeout, interval time.Duration
		wantErr           bool
	}{
		{5 * time.Minute, 0, false},
		{5 * time.Minute, time.Minute, false},
		{5 * time.Minute, 2 * time.Minute, true},
		{10 * time.Second, 5 * time.Second, true},
		{500 * time.Millisecond, time.Second, true}, // Would never check twice
		{-time.Second, 0, true},
	}
	for _, tt := range tests {
		config := testClientConfig(t, http.NotFoundHandler())
		config.ContainerPollTimeout, config.ContainerPollInterval = tt.timeout, tt.interval
		if err := config.Validate(); (err != nil) != tt.wantErr {
			t.Errorf("timeout %s, interval %s: err = %v, wantErr %v", tt.timeout, tt.interval, err, tt.wantErr)
		}
	}
}

// TestPublish_TimeoutKeepsThePublishError: a timeout of the HTTP client matches
// context.DeadlineExceeded too, but the caller's context is still live.
func TestPublish_TimeoutKeepsThePublishError(t *testing.T) {
	var publishing atomic.Bool
	api := publishAPI(nil)
	config := testClientConfig(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/12345/threads_publish" {
			publishing.Store(true)
		}
		if publishing.Load() {
			_ = r.ParseForm() // The server notices a lost client only after reading the body
			<-r.Context().Done()
			return
		}
		api.ServeHTTP(w, r)
	}))
	config.HTTPTimeout = 50 * time.Millisecond
	config.RetryConfig.MaxRetries = 0

	_, err := createImage(testClientWithConfig(t, config))
	if err == nil || !strings.Contains(err.Error(), "failed to publish image post") {
		t.Errorf("err = %v, want the publish error", err)
	}
}

func TestCreateCarouselPost_ReportsTheChildThatFailed(t *testing.T) {
	api := publishAPI(map[string][]apiResponse{
		"GET /slow":   {{200, `{"id":"slow","status":"IN_PROGRESS"}`}},
		"GET /broken": {{200, `{"id":"broken","status":"ERROR","error_message":"UNKNOWN"}`}},
	})
	start := time.Now()
	_, err := testClient(t, api).CreateCarouselPost(context.Background(), &CarouselPostContent{Children: []string{"slow", "broken"}})
	if !IsContainerError(err) || !strings.Contains(err.Error(), "child container 2 (broken)") {
		t.Errorf("err = %v, want the failure of child 2", err)
	}
	if took := time.Since(start); took > 900*time.Millisecond {
		t.Errorf("took %s, want the other child to be cancelled", took)
	}
}

func TestPublishing_NilContext(t *testing.T) {
	t.Parallel()
	api := publishAPI(map[string][]apiResponse{
		"GET /c1": {{200, `{"id":"c1","status":"IN_PROGRESS"}`}, {200, `{"id":"c1","status":"FINISHED"}`}},
		"GET /1":  {{200, `{"id":"1","status":"FINISHED"}`}},
		"GET /2":  {{200, `{"id":"2","status":"FINISHED"}`}},
	})
	client := testClient(t, api)
	overrideConfig(client, func(cfg *Config) { cfg.ContainerPollInterval = 100 * time.Millisecond })

	var ctx context.Context
	if _, err := client.CreateTextPost(ctx, &TextPostContent{Text: "hi"}); err != nil {
		t.Error(err)
	}
	if _, err := client.CreateCarouselPost(ctx, &CarouselPostContent{Children: []string{"1", "2"}}); err != nil {
		t.Error(err)
	}
}
