package threads

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// GetUser retrieves user profile information by user ID
func (c *Client) GetUser(ctx context.Context, userID UserID) (*User, error) {
	if !userID.Valid() {
		return nil, NewValidationError(400, ErrEmptyUserID, "Cannot retrieve user without ID", "user_id")
	}
	return c.getUserFields(ctx, userID, UserProfileFields)
}

// GetMe retrieves the authenticated user's profile information
func (c *Client) GetMe(ctx context.Context) (*User, error) {
	// Ensure we have a valid token
	if err := c.EnsureValidToken(ctx); err != nil {
		return nil, err
	}

	// Get user ID from token info
	userID := c.getUserID()
	if !UserID(userID).Valid() {
		return nil, NewAuthenticationError(401, "Invalid user ID", "Token contains an invalid user ID")
	}

	// Use the standard GetUser method for consistency
	return c.GetUser(ctx, ConvertToUserID(userID))
}

// GetUserFields retrieves specific fields for a user
func (c *Client) GetUserFields(ctx context.Context, userID UserID, fields []string) (*User, error) {
	if !userID.Valid() {
		return nil, NewValidationError(400, ErrEmptyUserID, "Cannot retrieve user without ID", "user_id")
	}

	if len(fields) == 0 {
		// Default to basic fields
		fields = []string{"id", "username", "threads_profile_picture_url", "threads_biography"}
	}

	// Validate fields against allowed fields from API documentation
	allowedFields := map[string]bool{
		"id":                          true,
		"username":                    true,
		"name":                        true,
		"threads_profile_picture_url": true,
		"threads_biography":           true,
		"is_verified":                 true,
		"recently_searched_keywords":  true,
		"is_eligible_for_geo_gating":  true,
	}

	var validFields []string
	for _, field := range fields {
		if allowedFields[field] {
			validFields = append(validFields, field)
		}
	}

	if len(validFields) == 0 {
		return nil, NewValidationError(400, "No valid fields specified", "Must specify at least one valid field", "fields")
	}

	return c.getUserFields(ctx, userID, strings.Join(validFields, ","))
}

func (c *Client) getUserFields(ctx context.Context, userID UserID, fields string) (*User, error) {
	// The API names some fields differently from User
	var apiUser struct {
		ID                       string         `json:"id"`
		Username                 string         `json:"username"`
		Name                     string         `json:"name"`
		ThreadsProfilePictureURL string         `json:"threads_profile_picture_url"`
		ThreadsBiography         string         `json:"threads_biography"`
		IsVerified               bool           `json:"is_verified"`
		RecentlySearchedKeywords []RecentSearch `json:"recently_searched_keywords"`
		IsEligibleForGeoGating   bool           `json:"is_eligible_for_geo_gating"`
	}
	if err := c.getJSON(ctx, "/"+userID.String(), url.Values{"fields": {fields}}, &apiUser, "user response"); err != nil {
		return nil, err
	}

	return &User{
		ID:                       apiUser.ID,
		Username:                 apiUser.Username,
		Name:                     apiUser.Name,
		ProfilePicURL:            apiUser.ThreadsProfilePictureURL,
		Biography:                apiUser.ThreadsBiography,
		IsVerified:               apiUser.IsVerified,
		RecentlySearchedKeywords: apiUser.RecentlySearchedKeywords,
		IsEligibleForGeoGating:   apiUser.IsEligibleForGeoGating,
	}, nil
}

// LookupPublicProfile looks up a public profile by username
func (c *Client) LookupPublicProfile(ctx context.Context, username string) (*PublicUser, error) {
	username, err := cleanUsername(username, "Cannot lookup profile without username")
	if err != nil {
		return nil, err
	}

	var publicUser PublicUser
	if err := c.getJSON(ctx, "/profile_lookup", url.Values{"username": {username}}, &publicUser, "public profile response"); err != nil {
		return nil, err
	}
	return &publicUser, nil
}

// GetPublicProfilePosts retrieves posts from a public profile by username
func (c *Client) GetPublicProfilePosts(ctx context.Context, username string, opts *PostsOptions) (*PostsResponse, error) {
	username, err := cleanUsername(username, "Cannot retrieve posts without username")
	if err != nil {
		return nil, err
	}
	return c.listPosts(ctx, "/profile_posts", url.Values{"username": {username}}, opts, PostExtendedFields, "public profile posts")
}

// cleanUsername removes surrounding space and a leading @, and refuses an
// empty username with details.
func cleanUsername(username, details string) (string, error) {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	if username == "" {
		return "", NewValidationError(400, "Username is required", details, "username")
	}
	return username, nil
}

// GetUserReplies retrieves all replies created by a user
func (c *Client) GetUserReplies(ctx context.Context, userID UserID, opts *PostsOptions) (*RepliesResponse, error) {
	if !userID.Valid() {
		return nil, NewValidationError(400, ErrEmptyUserID, "Cannot retrieve replies without user ID", "user_id")
	}

	replies, err := c.listPosts(ctx, fmt.Sprintf("/%s/replies", userID), url.Values{}, opts, ReplyFields, "user replies")
	if err != nil {
		return nil, err
	}
	return &RepliesResponse{Data: replies.Data, Paging: replies.Paging}, nil
}
