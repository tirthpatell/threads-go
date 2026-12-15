package threads

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
)

const testOEmbedBody = `{
	"type": "rich",
	"version": "1.0",
	"html": "<blockquote class=\"text-post-media\"></blockquote>",
	"provider_name": "Threads",
	"provider_url": "https://www.threads.com/",
	"width": 658
}`

func TestGetOEmbed_Success(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oembed" {
			t.Errorf("expected path /oembed, got %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("expected no Authorization header, got %q", got)
		}
		q := r.URL.Query()
		if got := q.Get("url"); got != "https://www.threads.com/@meta/post/DDzbnVKx57R" {
			t.Errorf("unexpected url parameter: %s", got)
		}
		for _, param := range []string{"maxwidth", "theme", "access_token"} {
			if q.Has(param) {
				t.Errorf("expected no %s parameter, got %s", param, q.Get(param))
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(testOEmbedBody))
	}
	client := testClient(t, http.HandlerFunc(handler))

	resp, err := client.GetOEmbed(context.Background(), " https://www.threads.com/@meta/post/DDzbnVKx57R ", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := OEmbedResponse{
		HTML:         `<blockquote class="text-post-media"></blockquote>`,
		ProviderName: "Threads",
		ProviderURL:  "https://www.threads.com/",
		Type:         "rich",
		Version:      "1.0",
		Width:        658,
	}
	if *resp != want {
		t.Errorf("unexpected response: %+v", *resp)
	}
}

func TestGetOEmbed_NoUserToken(t *testing.T) {
	client := testClient(t, jsonHandler(200, testOEmbedBody))
	if err := client.ClearToken(); err != nil {
		t.Fatalf("ClearToken: %v", err)
	}

	if _, err := client.GetOEmbed(context.Background(), "https://www.threads.com/@meta", nil); err != nil {
		t.Fatalf("expected oEmbed to work without a user token, got %v", err)
	}
}

func TestGetOEmbed_WithOptions(t *testing.T) {
	tests := []struct {
		name      string
		opts      *OEmbedOptions
		wantWidth string
		wantTheme string
	}{
		{"empty options", &OEmbedOptions{}, "", ""},
		{"minimum width", &OEmbedOptions{MaxWidth: MinOEmbedWidth}, "320", ""},
		{"maximum width", &OEmbedOptions{MaxWidth: MaxOEmbedWidth}, "658", ""},
		{"dark theme", &OEmbedOptions{Theme: OEmbedThemeDark}, "", "dark"},
		{"width and auto theme", &OEmbedOptions{MaxWidth: 400, Theme: OEmbedThemeAuto}, "400", "auto"},
		{"light theme", &OEmbedOptions{Theme: OEmbedThemeLight}, "", "light"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if got := q.Get("maxwidth"); got != tt.wantWidth {
					t.Errorf("expected maxwidth=%q, got %q", tt.wantWidth, got)
				}
				if got := q.Get("theme"); got != tt.wantTheme {
					t.Errorf("expected theme=%q, got %q", tt.wantTheme, got)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(200)
				_, _ = w.Write([]byte(testOEmbedBody))
			}
			client := testClient(t, http.HandlerFunc(handler))

			if _, err := client.GetOEmbed(context.Background(), "https://www.threads.com/share/NTMbbBtgS", tt.opts); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestGetOEmbed_InvalidInput(t *testing.T) {
	var calls atomic.Int32
	client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))

	tests := []struct {
		name      string
		url       string
		opts      *OEmbedOptions
		wantField string
	}{
		{"empty url", "", nil, "url"},
		{"blank url", "   ", nil, "url"},
		{"width too small", "https://www.threads.com/@meta", &OEmbedOptions{MaxWidth: MinOEmbedWidth - 1}, "maxwidth"},
		{"width too large", "https://www.threads.com/@meta", &OEmbedOptions{MaxWidth: MaxOEmbedWidth + 1}, "maxwidth"},
		{"negative width", "https://www.threads.com/@meta", &OEmbedOptions{MaxWidth: -1}, "maxwidth"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := client.GetOEmbed(context.Background(), tt.url, tt.opts)
			var validationErr *ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("expected a ValidationError, got %v", err)
			}
			if validationErr.Field != tt.wantField {
				t.Errorf("expected field %s, got %s", tt.wantField, validationErr.Field)
			}
		})
	}
	if calls.Load() != 0 {
		t.Errorf("expected no request for invalid input, got %d", calls.Load())
	}
}

func TestGetOEmbed_APIError(t *testing.T) {
	client := testClient(t, jsonHandler(400, `{"error":{"message":"Invalid parameter","type":"OAuthException","code":100,"error_subcode":2207047,"is_transient":false}}`))

	_, err := client.GetOEmbed(context.Background(), "https://example.com/x", nil)
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("expected a ValidationError, got %v", err)
	}
}

func TestGetOEmbed_InvalidJSON(t *testing.T) {
	client := testClient(t, jsonHandler(200, `<html></html>`))

	if _, err := client.GetOEmbed(context.Background(), "https://www.threads.com/@meta", nil); err == nil {
		t.Fatal("expected an error for a non-JSON response")
	}
}
