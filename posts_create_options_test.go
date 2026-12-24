package threads

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// publishFlowServer answers the create, status, publish and post GET requests
// of the publishing flows and counts each kind of request. Each container
// reports IN_PROGRESS for its first inProgress status requests, then FINISHED,
// and the server keeps the arrival time of every status request by container.
// The post GET answers with postStatus.
type publishFlowServer struct {
	mu         sync.Mutex
	counts     map[string]int
	checks     map[string][]time.Time
	inProgress int
	postStatus int
}

func newPublishFlowServer() *publishFlowServer {
	return &publishFlowServer{
		counts:     map[string]int{},
		checks:     map[string][]time.Time{},
		postStatus: http.StatusOK,
	}
}

func (s *publishFlowServer) count(kind string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts[kind]++
}

// statusCheck records a status request for the container and returns how many
// it has had so far.
func (s *publishFlowServer) statusCheck(containerID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts["status"]++
	s.checks[containerID] = append(s.checks[containerID], time.Now())
	return len(s.checks[containerID])
}

// waits returns the time between each status request for the container and
// the one after it.
func (s *publishFlowServer) waits(containerID string) []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	times := s.checks[containerID]
	var gaps []time.Duration
	for i := 1; i < len(times); i++ {
		gaps = append(gaps, times[i].Sub(times[i-1]))
	}
	return gaps
}

// checkWaits fails the test unless the container had wantChecks status
// requests, each at least interval after the one before. For an interval
// shorter than the default it also wants one wait shorter than the default,
// which no wait can be if the default interval was used instead. Asking this
// of one wait only keeps the test steady on a slow machine.
func (s *publishFlowServer) checkWaits(t *testing.T, containerID string, wantChecks int, interval time.Duration) {
	t.Helper()
	gaps := s.waits(containerID)
	if len(gaps) != wantChecks-1 {
		t.Fatalf("container %s: %d status requests, want %d", containerID, len(gaps)+1, wantChecks)
	}
	shortest := gaps[0]
	for _, gap := range gaps {
		if gap < interval {
			t.Errorf("container %s: waited %s between checks, want at least %s", containerID, gap, interval)
		}
		if gap < shortest {
			shortest = gap
		}
	}
	if interval < DefaultContainerPollInterval && shortest >= DefaultContainerPollInterval {
		t.Errorf("container %s: shortest wait between checks was %s, want less than the default of %s",
			containerID, shortest, DefaultContainerPollInterval)
	}
}

func (s *publishFlowServer) snapshot() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]int, len(s.counts))
	for k, v := range s.counts {
		out[k] = v
	}
	return out
}

func (s *publishFlowServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	id := strings.TrimPrefix(r.URL.Path, "/")
	switch {
	case r.Method == "POST" && r.URL.Path == "/12345/threads_publish":
		s.count("publish")
		_, _ = w.Write([]byte(`{"id":"new_post"}`))
	case r.Method == "POST" && r.URL.Path == "/12345/threads":
		s.count("create")
		if r.FormValue("auto_publish_text") == "true" {
			_, _ = w.Write([]byte(`{"id":"new_post"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"parent"}`))
	case r.Method == "POST" && r.URL.Path == "/orig_post/repost":
		s.count("repost")
		_, _ = w.Write([]byte(`{"id":"new_post"}`))
	case r.Method == "GET" && id == "new_post":
		s.count("post")
		w.WriteHeader(s.postStatus)
		if s.postStatus != http.StatusOK {
			_, _ = w.Write([]byte(`{"error":{"message":"boom","code":1}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"new_post","text":"hi","permalink":"https://threads.net/p/1"}`))
	case r.Method == "GET":
		status := ContainerStatusFinished
		if s.statusCheck(id) <= s.inProgress {
			status = ContainerStatusInProgress
		}
		_, _ = w.Write([]byte(`{"id":"` + id + `","status":"` + status + `"}`))
	default:
		http.NotFound(w, r)
	}
}

func createImage(c *Client) (*Post, error) {
	return c.CreateImagePost(context.Background(), &ImagePostContent{ImageURL: "https://example.com/a.jpg", Text: "hi"})
}

func createCarousel(c *Client) (*Post, error) {
	return c.CreateCarouselPost(context.Background(), &CarouselPostContent{Text: "hi", Children: []string{"child_1", "child_2"}})
}

func createTextDirectly(c *Client) (*Post, error) {
	return c.CreateTextPost(context.Background(), &TextPostContent{Text: "hi", AutoPublishText: true})
}

func repost(c *Client) (*Post, error) {
	return c.RepostPost(context.Background(), ConvertToPostID("orig_post"))
}

// TestContainerPoll checks the number of checks and the wait between them for
// the default and for a configured interval.
func TestContainerPoll(t *testing.T) {
	tests := []struct {
		name         string
		configured   time.Duration
		wantAttempts int
		wantInterval time.Duration
	}{
		{"not set", 0, DefaultContainerPollMaxAttempts, DefaultContainerPollInterval},
		{"set to the default", time.Second, 30, time.Second},
		{"250 ms", 250 * time.Millisecond, 120, 250 * time.Millisecond},
		{"shortest allowed", 100 * time.Millisecond, 300, 100 * time.Millisecond},
		{"does not divide 30 s", 700 * time.Millisecond, 43, 700 * time.Millisecond},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testClient(t, http.NotFoundHandler())
			overrideConfig(client, func(cfg *Config) { cfg.ContainerPollInterval = tt.configured })

			attempts, interval := client.containerPoll()
			if attempts != tt.wantAttempts || interval != tt.wantInterval {
				t.Errorf("containerPoll() = %d, %s; want %d, %s", attempts, interval, tt.wantAttempts, tt.wantInterval)
			}
		})
	}
}

func TestConfigValidate_ContainerPollInterval(t *testing.T) {
	tests := []struct {
		interval time.Duration
		wantErr  bool
	}{
		{0, false},
		{100 * time.Millisecond, false},
		{250 * time.Millisecond, false},
		{time.Second, false},
		{99 * time.Millisecond, true},
		{time.Second + time.Millisecond, true},
		{30 * time.Second, true},
		{-time.Second, true},
	}

	for _, tt := range tests {
		t.Run(tt.interval.String(), func(t *testing.T) {
			config := testClientConfig(t, http.NotFoundHandler())
			config.ContainerPollInterval = tt.interval

			err := config.Validate()
			if tt.wantErr && (err == nil || !strings.Contains(err.Error(), "ContainerPollInterval")) {
				t.Errorf("Validate() = %v, want an error naming ContainerPollInterval", err)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("Validate() = %v, want nil", err)
			}
		})
	}
}

// TestSetDefaults_LeavesNewOptionsOff checks that a Config that does not
// mention the new options keeps them off.
func TestSetDefaults_LeavesNewOptionsOff(t *testing.T) {
	config := &Config{ClientID: "id", ClientSecret: "secret", RedirectURI: "https://example.com/callback"}
	config.SetDefaults()

	if config.ContainerPollInterval != 0 {
		t.Errorf("ContainerPollInterval = %s, want 0", config.ContainerPollInterval)
	}
	if config.SkipPostFetch {
		t.Error("SkipPostFetch = true, want false")
	}
}

// TestCreateImagePost_DefaultPolling checks that without the new options a
// container that is not ready at the first check is checked again one second
// later, and that the published post is fetched and returned.
func TestCreateImagePost_DefaultPolling(t *testing.T) {
	t.Parallel()
	server := newPublishFlowServer()
	server.inProgress = 1
	client := testClient(t, server)

	post, err := createImage(client)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if post.ID != "new_post" || post.Permalink == "" {
		t.Errorf("expected the fetched post, got %+v", post)
	}
	want := map[string]int{"create": 1, "status": 2, "publish": 1, "post": 1}
	if got := server.snapshot(); !reflect.DeepEqual(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
	server.checkWaits(t, "parent", 2, DefaultContainerPollInterval)
}

// TestCreateImagePost_ShorterPollInterval checks that a configured interval
// replaces the one-second wait between status checks.
func TestCreateImagePost_ShorterPollInterval(t *testing.T) {
	t.Parallel()
	const interval = 100 * time.Millisecond
	server := newPublishFlowServer()
	server.inProgress = 4
	client := testClient(t, server)
	overrideConfig(client, func(cfg *Config) { cfg.ContainerPollInterval = interval })

	post, err := createImage(client)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if post.ID != "new_post" {
		t.Errorf("post ID = %q, want new_post", post.ID)
	}
	want := map[string]int{"create": 1, "status": 5, "publish": 1, "post": 1}
	if got := server.snapshot(); !reflect.DeepEqual(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
	server.checkWaits(t, "parent", 5, interval)
}

// TestCreateCarouselPost_ShorterPollInterval checks that the configured
// interval also applies to a carousel's children and to its own container.
func TestCreateCarouselPost_ShorterPollInterval(t *testing.T) {
	t.Parallel()
	const interval = 100 * time.Millisecond
	server := newPublishFlowServer()
	server.inProgress = 4
	client := testClient(t, server)
	overrideConfig(client, func(cfg *Config) { cfg.ContainerPollInterval = interval })

	if _, err := createCarousel(client); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Both children and the carousel's own container are checked five times.
	for _, containerID := range []string{"child_1", "child_2", "parent"} {
		server.checkWaits(t, containerID, 5, interval)
	}
}

func TestSkipPostFetch(t *testing.T) {
	tests := []struct {
		name       string
		create     func(*Client) (*Post, error)
		skip       bool
		wantCounts map[string]int
	}{
		{"image with fetch", createImage, false, map[string]int{"create": 1, "status": 1, "publish": 1, "post": 1}},
		{"image without fetch", createImage, true, map[string]int{"create": 1, "status": 1, "publish": 1}},
		{"carousel with fetch", createCarousel, false, map[string]int{"create": 1, "status": 3, "publish": 1, "post": 1}},
		{"carousel without fetch", createCarousel, true, map[string]int{"create": 1, "status": 3, "publish": 1}},
		{"text published directly with fetch", createTextDirectly, false, map[string]int{"create": 1, "post": 1}},
		{"text published directly without fetch", createTextDirectly, true, map[string]int{"create": 1}},
		{"repost with fetch", repost, false, map[string]int{"repost": 1, "post": 1}},
		{"repost without fetch", repost, true, map[string]int{"repost": 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newPublishFlowServer()
			client := testClient(t, server)
			overrideConfig(client, func(cfg *Config) { cfg.SkipPostFetch = tt.skip })

			post, err := tt.create(client)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if post.ID != "new_post" {
				t.Errorf("post ID = %q, want new_post", post.ID)
			}
			if tt.skip && (post.Text != "" || post.Permalink != "") {
				t.Errorf("expected an ID-only post, got %+v", post)
			}
			if !tt.skip && post.Permalink == "" {
				t.Errorf("expected the fetched post, got %+v", post)
			}
			if got := server.snapshot(); !reflect.DeepEqual(got, tt.wantCounts) {
				t.Errorf("requests = %v, want %v", got, tt.wantCounts)
			}
		})
	}
}

// TestPostFetchFailure checks what a failed fetch after a successful publish
// returns: an error by default, as before the options existed, and nothing to
// fail on when the fetch is skipped.
func TestPostFetchFailure(t *testing.T) {
	creators := []struct {
		name   string
		create func(*Client) (*Post, error)
	}{
		{"image", createImage},
		{"carousel", createCarousel},
		{"text published directly", createTextDirectly},
		{"repost", repost},
	}

	for _, tt := range creators {
		t.Run(tt.name+", default", func(t *testing.T) {
			server := newPublishFlowServer()
			server.postStatus = http.StatusInternalServerError
			client := testClient(t, server)
			disableRetries(client)

			post, err := tt.create(client)
			if err == nil {
				t.Fatalf("expected the fetch error, got post %+v", post)
			}
			if got := server.snapshot()["post"]; got != 1 {
				t.Errorf("post fetches = %d, want 1", got)
			}
		})
		t.Run(tt.name+", fetch skipped", func(t *testing.T) {
			server := newPublishFlowServer()
			server.postStatus = http.StatusInternalServerError
			client := testClient(t, server)
			disableRetries(client)
			overrideConfig(client, func(cfg *Config) { cfg.SkipPostFetch = true })

			post, err := tt.create(client)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if post.ID != "new_post" {
				t.Errorf("post ID = %q, want new_post", post.ID)
			}
			if got := server.snapshot()["post"]; got != 0 {
				t.Errorf("post fetches = %d, want 0", got)
			}
		})
	}
}
