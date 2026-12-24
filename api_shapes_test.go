package threads

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// The JSON in this file has the shapes of Meta's documentation.

func TestPost_TaggedLocation(t *testing.T) {
	for name, body := range map[string]string{
		"as posts return it": `{"id":"1","location_id":"9","location":{"data":[{"id":"9","name":"HQ","latitude":37.5}]}}`,
		"as a plain object":  `{"id":"1","location_id":"9","location":{"id":"9","name":"HQ","latitude":37.5}}`,
	} {
		var post Post
		if err := json.Unmarshal([]byte(body), &post); err != nil {
			t.Fatal(err)
		}
		if post.Location == nil || *post.Location != (Location{ID: "9", Name: "HQ", Latitude: 37.5}) {
			t.Errorf("%s: location = %+v", name, post.Location)
		}
	}

	var post Post
	if err := json.Unmarshal([]byte(`{"id":"1","location":{"data":[]}}`), &post); err != nil || *post.Location != (Location{}) {
		t.Errorf("empty list: location = %+v, err = %v", post.Location, err)
	}
}

// TestPollFieldsAreRequested: without its subfields a poll comes back without votes.
func TestPollFieldsAreRequested(t *testing.T) {
	for name, fields := range map[string]string{"PostExtendedFields": PostExtendedFields, "PublicPostFields": PublicPostFields, "ReplyFields": ReplyFields} {
		if !strings.Contains(fields, "poll_attachment{") || !strings.Contains(fields, "total_votes") {
			t.Errorf("%s requests no poll results: %s", name, fields)
		}
	}
	var post Post
	err := json.Unmarshal([]byte(`{"id":"1","poll_attachment":{"option_a":"one","option_b":"two","option_a_votes_percentage":0.25,"option_b_votes_percentage":0.75,"total_votes":4,"expiration_timestamp":"2026-12-22T23:00:00+0000"}}`), &post)
	if err != nil || post.PollAttachment.TotalVotes != 4 || post.PollAttachment.OptionBVotesPercentage != 0.75 || post.PollAttachment.ExpirationTimestamp.IsZero() {
		t.Errorf("poll = %+v, err = %v", post.PollAttachment, err)
	}
}

func TestInsights_NestedValues(t *testing.T) {
	client := testClient(t, jsonHandler(200, `{"data":[
		{"name":"follower_demographics","period":"lifetime","total_value":{"breakdowns":[
			{"dimension_keys":["country"],"results":[{"dimension_values":["US"],"value":3400},{"dimension_values":["GB"],"value":850}]}]}},
		{"name":"clicks","period":"day","link_total_values":[{"value":11,"link_url":"https://ai.meta.com/blog/"}]}
	]}`))

	insights, err := client.GetAccountInsights(context.Background(), "12345", []string{"follower_demographics", "clicks"}, "")
	if err != nil {
		t.Fatal(err)
	}
	results := insights.Data[0].TotalValue.Breakdowns[0].Results
	if len(results) != 2 || results[1].DimensionValues[0] != "GB" || results[1].Value != 850 {
		t.Errorf("breakdown = %+v", results)
	}
	links := insights.Data[1].LinkTotalValues
	if len(links) != 1 || links[0].Value != 11 || links[0].LinkURL != "https://ai.meta.com/blog/" {
		t.Errorf("clicks = %+v", links)
	}
}

func TestInsights_NeedToken(t *testing.T) {
	api := &fakeAPI{}
	client := testClientNoAuth(t, api)
	if _, err := client.GetPostInsights(context.Background(), "1", nil); !IsAuthenticationError(err) {
		t.Errorf("post insights: err = %v, want an AuthenticationError", err)
	}
	if _, err := client.GetAccountInsightsWithOptions(context.Background(), "1", nil); !IsAuthenticationError(err) {
		t.Errorf("account insights: err = %v, want an AuthenticationError", err)
	}
	if len(api.calls) != 0 {
		t.Errorf("sent %v without a token", api.calls)
	}
}

func TestTime_JSON(t *testing.T) {
	data, err := json.Marshal(struct{ T Time }{Time{time.Date(2026, 1, 2, 3, 4, 5, 600, time.UTC)}})
	if err != nil || string(data) != `{"T":"2026-01-02T03:04:05Z"}` {
		t.Errorf("marshalled %s, %v", data, err)
	}
	for _, empty := range []string{`""`, `null`} {
		var got Time
		if err := json.Unmarshal([]byte(empty), &got); err != nil || !got.IsZero() {
			t.Errorf("%s: time = %v, err = %v", empty, got, err)
		}
	}
}

func TestErrors_RateLimitCodes(t *testing.T) {
	tests := []struct {
		name         string
		status       int
		body         string
		wantRequests int
	}{
		{"code 4 as 403", 403, `{"error":{"message":"Application request limit reached","code":4}}`, 1},
		{"code 17 as 400", 400, `{"error":{"message":"User request limit reached","code":17}}`, 1},
		{"code 4, transient", 403, `{"error":{"message":"Application request limit reached","code":4,"is_transient":true}}`, 4},
		{"429", 429, `{"error":{"message":"slow down","code":1}}`, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{routes: map[string][]apiResponse{"GET /1": {{tt.status, tt.body}}}}
			_, err := testClient(t, api).GetPost(context.Background(), "1")
			if !IsRateLimitError(err) || IsAuthenticationError(err) || IsValidationError(err) {
				t.Errorf("err = %v, want only a RateLimitError", err)
			}
			if got := api.count("GET /1"); got != tt.wantRequests {
				t.Errorf("requests = %d, want %d", got, tt.wantRequests)
			}
		})
	}
}

func TestErrors_RetryAfter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		header       string
		value        string
		maxDelay     time.Duration
		wantRequests int
		wantAfter    time.Duration
	}{
		{"seconds, longer than MaxDelay", "Retry-After", "60", 5 * time.Millisecond, 1, time.Minute},
		{"date, longer than MaxDelay", "Retry-After", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat), 5 * time.Millisecond, 1, time.Hour},
		{"waited for", "Retry-After", "1", 2 * time.Second, 2, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var times []time.Time
			config := testClientConfig(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				times = append(times, time.Now())
				if len(times) == 2 {
					_, _ = w.Write([]byte(`{"id":"1"}`))
					return
				}
				w.Header().Set(tt.header, tt.value)
				w.WriteHeader(429)
			}))
			config.RetryConfig.MaxDelay = tt.maxDelay

			_, err := testClientWithConfig(t, config).GetPost(context.Background(), "1")
			if len(times) != tt.wantRequests {
				t.Fatalf("requests = %d, want %d", len(times), tt.wantRequests)
			}
			if tt.wantAfter == 0 {
				if waited := times[1].Sub(times[0]); err != nil || waited < time.Second {
					t.Errorf("waited %s, err = %v; want at least the Retry-After", waited, err)
				}
				return
			}
			var rateErr *RateLimitError
			if !errors.As(err, &rateErr) || rateErr.RetryAfter > tt.wantAfter || rateErr.RetryAfter < tt.wantAfter-5*time.Second {
				t.Errorf("err = %v, want RetryAfter %s", err, tt.wantAfter)
			}
		})
	}
}

// TestErrors_RetryAfterHoldsBackNothingElse: the wait is about one request, and
// can be long. The client's other requests must go through.
func TestErrors_RetryAfterHoldsBackNothingElse(t *testing.T) {
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/keyword_search" {
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(429)
			return
		}
		_, _ = w.Write([]byte(`{"id":"1"}`))
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.KeywordSearch(ctx, "go", nil); !IsRateLimitError(err) {
		t.Errorf("err = %v, want a RateLimitError", err)
	}
	if _, err := client.GetPost(ctx, "1"); err != nil {
		t.Errorf("another endpoint is held back: %v", err)
	}
}

// TestErrors_RetryAfterBeyondDeadline: the rate limit is more useful to the
// caller than the deadline it would run into.
func TestErrors_RetryAfterBeyondDeadline(t *testing.T) {
	config := testClientConfig(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "20")
		w.WriteHeader(429)
	}))
	config.RetryConfig.MaxDelay = 30 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	_, err := testClientWithConfig(t, config).GetPost(ctx, "1")
	if !IsRateLimitError(err) || time.Since(start) > 2*time.Second {
		t.Errorf("err = %v after %s, want a RateLimitError at once", err, time.Since(start))
	}
}

// TestRateLimiter_EndsWithASuccess: a request that got through with quota left
// ends the wait of all others.
func TestRateLimiter_EndsWithASuccess(t *testing.T) {
	t.Parallel()
	limiter := NewRateLimiter(&RateLimiterConfig{})
	limiter.MarkRateLimited(time.Now().Add(300 * time.Millisecond))
	waited := make(chan error, 1)
	go func() { waited <- limiter.Wait(context.Background()) }()
	time.Sleep(50 * time.Millisecond)

	limiter.UpdateFromHeaders(&RateLimitInfo{Limit: 100, Remaining: 99, Reset: time.Now().Add(time.Hour)})
	if limiter.ShouldWait() {
		t.Error("still limited after a success")
	}
	select {
	case err := <-waited:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the waiting request was held back until the new reset time")
	}
}

func TestErrors_UserMessage(t *testing.T) {
	client := testClient(t, jsonHandler(400, `{"error":{"message":"The requested resource does not exist","code":24,"error_subcode":4279056,"error_user_title":"Media Not Found","error_user_msg":"The requested media could not be embedded"}}`))
	_, err := client.GetOEmbed(context.Background(), "https://www.threads.com/@meta/post/A", nil)
	var valErr *ValidationError
	if !errors.As(err, &valErr) || valErr.UserTitle != "Media Not Found" || valErr.UserMessage != "The requested media could not be embedded" {
		t.Errorf("err = %#v", err)
	}
}

func TestErrors_DetailsAreValidUTF8(t *testing.T) {
	details := truncateDetails([]byte(strings.Repeat("é", 400) + "x"))
	if !utf8.ValidString(details) || len(details) > 503 {
		t.Errorf("details = %d bytes, valid UTF-8: %v", len(details), utf8.ValidString(details))
	}
}

func TestActions_SuccessFalse(t *testing.T) {
	failed := []apiResponse{{200, `{"success":false}`}}
	client := testClient(t, &fakeAPI{routes: map[string][]apiResponse{
		"GET /1": {{200, `{"id":"1","owner":{"id":"12345"}}`}}, "DELETE /1": failed,
		"POST /1/manage_reply": failed, "POST /1/manage_pending_reply": failed,
	}})
	ctx := context.Background()
	for name, action := range map[string]func() error{
		"DeletePost":          func() error { _, err := client.DeletePost(ctx, "1"); return err },
		"HideReply":           func() error { return client.HideReply(ctx, "1") },
		"UnhideReply":         func() error { return client.UnhideReply(ctx, "1") },
		"ApprovePendingReply": func() error { return client.ApprovePendingReply(ctx, "1") },
		"IgnorePendingReply":  func() error { return client.IgnorePendingReply(ctx, "1") },
	} {
		if err := action(); !IsAPIError(err) {
			t.Errorf("%s: err = %v, want an APIError", name, err)
		}
	}
}

// TestDelete_Requests: the token's user ID settles the ownership of a post that
// has an owner, so the profile is not requested.
func TestDelete_Requests(t *testing.T) {
	for name, remove := range map[string]func(*Client) (string, error){
		"DeletePost": func(c *Client) (string, error) { return c.DeletePost(context.Background(), "1") },
		"DeletePostWithConfirmation": func(c *Client) (string, error) {
			return c.DeletePostWithConfirmation(context.Background(), "1", func(*Post) bool { return true })
		},
	} {
		api := &fakeAPI{routes: map[string][]apiResponse{
			"GET /1":    {{200, `{"id":"1","owner":{"id":"12345"}}`}},
			"DELETE /1": {{200, `{"success":true,"deleted_id":"1"}`}},
		}}
		id, err := remove(testClient(t, api))
		if err != nil || id != "1" {
			t.Errorf("%s = %q, %v", name, id, err)
		}
		if got := strings.Join(api.calls, ", "); got != "GET /1, DELETE /1" {
			t.Errorf("%s sent %s", name, got)
		}
	}
}

func TestDeleteWithConfirmation_TokenExpiresMeanwhile(t *testing.T) {
	api := &fakeAPI{routes: map[string][]apiResponse{
		"GET /1":     {{200, `{"id":"1","owner":{"id":"12345"}}`}},
		refreshRoute: {{200, `{"access_token":"new","token_type":"bearer","expires_in":5184000}`}},
		"DELETE /1":  {{200, `{"success":true,"deleted_id":"1"}`}},
	}}
	client := testClient(t, api)
	_, err := client.DeletePostWithConfirmation(context.Background(), "1", func(*Post) bool {
		setToken(t, client, "old", -time.Minute)
		return true
	})
	if err != nil || api.count(refreshRoute) != 1 {
		t.Errorf("err = %v, requests = %v; want a refresh before the delete", err, api.calls)
	}
}

func TestDeleteWithConfirmation_OtherOwner(t *testing.T) {
	api := &fakeAPI{routes: map[string][]apiResponse{
		"GET /1":     {{200, `{"id":"1","owner":{"id":"999"}}`}},
		"GET /12345": {{200, `{"id":"12345","username":"me"}`}},
	}}
	_, err := testClient(t, api).DeletePostWithConfirmation(context.Background(), "1", func(*Post) bool { return true })
	if !IsAuthenticationError(err) || api.count("DELETE /1") != 0 {
		t.Errorf("err = %v, requests = %v; want a refusal", err, api.calls)
	}
}

// TestOtherUsersPosts: the API refuses allowlisted_country_codes with code 10 for
// posts of other users, and with it the whole request.
func TestOtherUsersPosts(t *testing.T) {
	var requests []string
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		if strings.Contains(r.URL.Query().Get("fields"), "allowlisted_country_codes") {
			w.WriteHeader(500)
			_, _ = w.Write([]byte(code10))
			return
		}
		_, _ = w.Write([]byte(`{"id":"1","data":[{"id":"1"}]}`))
	}))
	ctx := context.Background()

	if post, err := client.GetPost(ctx, "1"); err != nil || post.ID != "1" {
		t.Errorf("GetPost = %+v, %v", post, err)
	}
	if len(requests) != 2 {
		t.Errorf("requests = %v, want one more without the refused field", requests)
	}
	if _, err := client.GetPublicProfilePosts(ctx, "meta", nil); err != nil {
		t.Errorf("GetPublicProfilePosts: %v", err)
	}
	if _, err := client.GetUserMentions(ctx, "12345", nil); err != nil {
		t.Errorf("GetUserMentions: %v", err)
	}
	if _, err := client.KeywordSearch(ctx, "go", nil); err != nil {
		t.Errorf("KeywordSearch: %v", err)
	}
	if _, err := client.GetPostFields(ctx, "1", []string{"id"}); err != nil {
		t.Errorf("GetPostFields: %v", err)
	}
	if len(requests) != 6 {
		t.Errorf("requests = %v, want one each", requests)
	}
}

func TestFieldsOption(t *testing.T) {
	fields := []string{"id", "text"}
	api := &fakeAPI{}
	client := testClient(t, api)
	ctx := context.Background()
	_, _ = client.KeywordSearch(ctx, "go", &SearchOptions{Fields: fields})
	_, _ = client.GetReplies(ctx, "1", &RepliesOptions{Fields: fields})
	_, _ = client.GetConversation(ctx, "1", &RepliesOptions{Fields: fields})
	_, _ = client.GetPendingReplies(ctx, "1", &PendingRepliesOptions{Fields: fields})
	for i, form := range api.forms {
		if got := form.Get("fields"); got != "id,text" {
			t.Errorf("%s: fields = %q", api.calls[i], got)
		}
	}
	if len(api.forms) != 4 {
		t.Errorf("requests = %v", api.calls)
	}
}

func TestValidateLinkCount_OneLinkManyWays(t *testing.T) {
	client := newBareClient(t)
	text := "https://a.com https://a.com, https://a.com. https://a.com! (https://a.com) https://a.com? https://a.com/;"
	if err := client.ValidateTextPostContent(&TextPostContent{Text: text}); err != nil {
		t.Errorf("one link counted as many: %v", err)
	}

	// An attached link that is in the text counts once, even if it ends in punctuation
	wiki := "https://en.wikipedia.org/wiki/Go_(programming_language)"
	err := client.ValidateTextPostContent(&TextPostContent{Text: "https://a.com https://b.com https://c.com https://d.com " + wiki, LinkAttachment: wiki})
	if err != nil {
		t.Errorf("the attached link counted twice: %v", err)
	}

	// The link of a text attachment counts too
	five := "https://a.com https://b.com https://c.com https://d.com https://e.com"
	err = client.ValidateTextPostContent(&TextPostContent{Text: five, TextAttachment: &TextAttachment{Plaintext: "x", LinkAttachmentURL: "https://f.com"}})
	if !IsValidationError(err) {
		t.Errorf("err = %v, want a ValidationError for six links", err)
	}
}

// pagedReader serves the pages in order and records the options of each call.
type pagedReader struct {
	PostReader
	pages []*PostsResponse
	seen  []PostsOptions
}

func (r *pagedReader) GetUserPostsWithOptions(_ context.Context, _ UserID, opts *PostsOptions) (*PostsResponse, error) {
	r.seen = append(r.seen, *opts)
	if len(r.seen) > len(r.pages) || r.pages[len(r.seen)-1] == nil {
		return nil, errors.New("no such page")
	}
	return r.pages[len(r.seen)-1], nil
}

func pageOf(id, after string) *PostsResponse {
	return &PostsResponse{Data: []Post{{ID: id}}, Paging: Paging{Cursors: &PagingCursors{After: after}}}
}

func TestPostIterator_Cursors(t *testing.T) {
	t.Run("before is dropped after the first page", func(t *testing.T) {
		reader := &pagedReader{pages: []*PostsResponse{pageOf("1", "a"), pageOf("2", "")}}
		posts, err := NewPostIterator(reader, "1", &PostsOptions{Before: "b"}).Collect(context.Background())
		if err != nil || len(posts) != 2 {
			t.Fatalf("posts = %v, err = %v", posts, err)
		}
		if reader.seen[0].Before != "b" || reader.seen[1].Before != "" || reader.seen[1].After != "a" {
			t.Errorf("options = %+v", reader.seen)
		}
	})
	t.Run("a cursor that does not move ends the iteration", func(t *testing.T) {
		reader := &pagedReader{pages: []*PostsResponse{pageOf("1", "a"), pageOf("2", "a")}}
		posts, err := NewPostIterator(reader, "1", nil).Collect(context.Background())
		if err != nil || len(posts) != 2 {
			t.Errorf("posts = %v, err = %v; want both pages", posts, err)
		}
	})
	t.Run("a failed page keeps the ones before it", func(t *testing.T) {
		reader := &pagedReader{pages: []*PostsResponse{pageOf("1", "a"), nil, pageOf("2", "")}}
		iterator := NewPostIterator(reader, "1", nil)
		posts, err := iterator.Collect(context.Background())
		if err == nil || len(posts) != 1 {
			t.Fatalf("posts = %v, err = %v; want the first page and an error", posts, err)
		}
		posts, err = iterator.Collect(context.Background())
		if err != nil || len(posts) != 1 || posts[0].ID != "2" {
			t.Errorf("posts = %v, err = %v; want the rest", posts, err)
		}
	})
}
