package threads

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
)

const testAppToken = "TH|test-client-id|test-client-secret"

// appTokenHandler fails the test unless the request carries the app access
// token in the Authorization header and nowhere in the URL.
func appTokenHandler(t *testing.T, check func(r *http.Request), body string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testAppToken {
			t.Errorf("expected the app access token in the Authorization header, got %q", got)
		}
		if r.URL.Query().Has("access_token") {
			t.Error("the app access token must not be sent in the URL")
		}
		if check != nil {
			check(r)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(body))
	}
}

func TestGetTrendingTopics_Success(t *testing.T) {
	client := testClient(t, appTokenHandler(t, func(r *http.Request) {
		if r.URL.Path != "/trending_topics" {
			t.Errorf("expected path /trending_topics, got %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("country_code"); got != "US" {
			t.Errorf("expected country_code=US, got %s", got)
		}
	}, `{"trends": [
		{"title": "Solar eclipse 2026", "description": "Total solar eclipse", "trend_id": "9876543210123456"},
		{"title": "World Cup draw", "trend_id": "1234567890987654"}
	]}`))

	resp, err := client.GetTrendingTopics(context.Background(), " us ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Trends) != 2 {
		t.Fatalf("expected 2 trends, got %d", len(resp.Trends))
	}
	first := resp.Trends[0]
	if first.TrendID != "9876543210123456" || first.Title != "Solar eclipse 2026" || first.Description != "Total solar eclipse" {
		t.Errorf("unexpected first trend: %+v", first)
	}
	if resp.Trends[1].Description != "" {
		t.Errorf("expected an empty description, got %q", resp.Trends[1].Description)
	}
}

func TestGetTrendingTopics_NoUserToken(t *testing.T) {
	client := testClient(t, appTokenHandler(t, nil, `{"trends": []}`))
	if err := client.ClearToken(); err != nil {
		t.Fatalf("ClearToken: %v", err)
	}

	if _, err := client.GetTrendingTopics(context.Background(), "JP"); err != nil {
		t.Fatalf("expected trending topics to work without a user token, got %v", err)
	}
}

func TestGetTrendingTopics_InvalidCountryCode(t *testing.T) {
	var calls atomic.Int32
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))

	for _, code := range []string{"", "  ", "U", "USA", "U1", "U S", "ÜS"} {
		_, err := client.GetTrendingTopics(context.Background(), code)
		var validationErr *ValidationError
		if !errors.As(err, &validationErr) {
			t.Errorf("country code %q: expected a ValidationError, got %v", code, err)
			continue
		}
		if validationErr.Field != "country_code" {
			t.Errorf("country code %q: expected field country_code, got %s", code, validationErr.Field)
		}
	}
	if calls.Load() != 0 {
		t.Errorf("expected no request for invalid country codes, got %d", calls.Load())
	}
}

func TestGetTrendingTopics_APIError(t *testing.T) {
	client := testClient(t, jsonHandler(400, `{"error":{"message":"Invalid parameter","type":"OAuthException","code":100}}`))

	_, err := client.GetTrendingTopics(context.Background(), "ZZ")
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("expected a ValidationError, got %v", err)
	}
}

func TestGetTrendingTopics_InvalidJSON(t *testing.T) {
	client := testClient(t, jsonHandler(200, `not json`))

	if _, err := client.GetTrendingTopics(context.Background(), "US"); err == nil {
		t.Fatal("expected an error for a non-JSON response")
	}
}

func TestGetTrendingTopicPosts_DefaultFields(t *testing.T) {
	client := testClient(t, appTokenHandler(t, func(r *http.Request) {
		if r.URL.Path != "/9876543210123456/posts" {
			t.Errorf("expected path /9876543210123456/posts, got %s", r.URL.Path)
		}
		q := r.URL.Query()
		if got := q.Get("fields"); got != TrendingPostFields {
			t.Errorf("expected the default fields, got %s", got)
		}
		for _, param := range []string{"trending_post_type", "limit", "before", "after"} {
			if q.Has(param) {
				t.Errorf("expected no %s parameter, got %s", param, q.Get(param))
			}
		}
	}, `{
		"data": [
			{"id": "18012345678901234", "text": "Eclipse from my rooftop", "media_type": "IMAGE", "media_url": "https://example.com/a.jpg"},
			{"id": "18098765432109876", "text": "Fun fact", "media_type": "TEXT_POST"}
		],
		"paging": {"cursors": {"after": "next-page"}}
	}`))

	resp, err := client.GetTrendingTopicPosts(context.Background(), TrendID("9876543210123456"), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Data) != 2 {
		t.Fatalf("expected 2 posts, got %d", len(resp.Data))
	}
	if resp.Data[0].MediaURL != "https://example.com/a.jpg" {
		t.Errorf("unexpected media URL: %s", resp.Data[0].MediaURL)
	}
	if resp.Paging.Cursors == nil || resp.Paging.Cursors.After != "next-page" {
		t.Errorf("expected the after cursor, got %+v", resp.Paging)
	}
}

func TestGetTrendingTopicPosts_WithOptions(t *testing.T) {
	client := testClient(t, appTokenHandler(t, func(r *http.Request) {
		q := r.URL.Query()
		want := map[string]string{
			"trending_post_type": "recent",
			"limit":              "10",
			"before":             "b",
			"after":              "a",
			"fields":             "id,permalink",
		}
		for param, value := range want {
			if got := q.Get(param); got != value {
				t.Errorf("expected %s=%s, got %s", param, value, got)
			}
		}
	}, `{"data": [], "paging": {}}`))

	_, err := client.GetTrendingTopicPosts(context.Background(), TrendID("123"), &TrendingPostsOptions{
		PostType: TrendingPostTypeRecent,
		Limit:    10,
		Before:   "b",
		After:    "a",
		Fields:   []string{"id", "permalink"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGetTrendingTopicPosts_InvalidTrendID(t *testing.T) {
	var calls atomic.Int32
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))

	for _, id := range []string{"", "123/posts", "123?fields=id"} {
		_, err := client.GetTrendingTopicPosts(context.Background(), TrendID(id), nil)
		var validationErr *ValidationError
		if !errors.As(err, &validationErr) {
			t.Errorf("trend ID %q: expected a ValidationError, got %v", id, err)
		}
	}
	if calls.Load() != 0 {
		t.Errorf("expected no request for invalid trend IDs, got %d", calls.Load())
	}
}

func TestGetTrendingTopicPosts_AccessDenied(t *testing.T) {
	client := testClient(t, jsonHandler(403, `{"error":{"message":"Application does not have permission for this action","type":"OAuthException","code":10}}`))
	disableRetries(client)

	_, err := client.GetTrendingTopicPosts(context.Background(), TrendID("123"), nil)
	var authErr *AuthenticationError
	if !errors.As(err, &authErr) {
		t.Fatalf("expected an AuthenticationError, got %v", err)
	}
}

func TestGetTrendingTopics_NoAppCredentials(t *testing.T) {
	var calls atomic.Int32
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	overrideConfig(client, func(cfg *Config) { cfg.ClientSecret = "" })

	_, err := client.GetTrendingTopics(context.Background(), "US")
	var authErr *AuthenticationError
	if !errors.As(err, &authErr) {
		t.Fatalf("expected an AuthenticationError, got %v", err)
	}
	if calls.Load() != 0 {
		t.Errorf("expected no request without app credentials, got %d", calls.Load())
	}
}

func TestConvertToTrendID(t *testing.T) {
	if got := ConvertToTrendID("123"); got.String() != "123" {
		t.Errorf("expected 123, got %s", got)
	}
}
