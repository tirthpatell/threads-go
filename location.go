package threads

import (
	"context"
	"fmt"
	"net/url"
)

// SearchLocations searches for locations by query, by coordinates, or by both.
// The API needs latitude and longitude together. Until the app has advanced
// access to threads_location_tagging, it searches for "Menlo Park" instead.
func (c *Client) SearchLocations(ctx context.Context, query string, latitude, longitude *float64) (*LocationSearchResponse, error) {
	// Build query parameters
	params := url.Values{
		"fields": {LocationFields}, // Include all location fields for search results
	}

	// At least one parameter must be provided
	hasParams := false

	if query != "" {
		params.Set("q", query)
		hasParams = true
	}

	if latitude != nil {
		params.Set("latitude", fmt.Sprintf("%f", *latitude))
		hasParams = true
	}

	if longitude != nil {
		params.Set("longitude", fmt.Sprintf("%f", *longitude))
		hasParams = true
	}

	if !hasParams {
		return nil, NewValidationError(400, "At least one search parameter required", "Must provide a query, or both latitude and longitude", "search_params")
	}

	var locations LocationSearchResponse
	if err := c.getJSON(ctx, "/location_search", params, &locations, "location search response"); err != nil {
		return nil, err
	}
	return &locations, nil
}

// GetLocation retrieves location details
func (c *Client) GetLocation(ctx context.Context, locationID LocationID) (*Location, error) {
	if !locationID.Valid() {
		return nil, NewValidationError(400, "Location ID is required", "locationID cannot be empty", "location_id")
	}

	var location Location
	if err := c.getJSON(ctx, "/"+locationID.String(), url.Values{"fields": {LocationFields}}, &location, "location details"); err != nil {
		return nil, fmt.Errorf("failed to get location: %w", err)
	}
	return &location, nil
}
