// internal/lastfm/lastfm.go

// Package lastfm reads what listeners call a song.
package lastfm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const (
	maxTags = 8
	// notFound is the error number for an unknown song.
	notFound = 6
)

// Client asks the Last.fm API.
type Client struct {
	key, url string
	http     http.Client
}

// New returns a client for this API key.
func New(key string) *Client {
	return &Client{key: key, url: "https://ws.audioscrobbler.com/2.0/", http: http.Client{Timeout: 20 * time.Second}}
}

type tag struct {
	Name string `json:"name"`
}

// Tags returns the most used tags of a song, or none when Last.fm does not know it.
func (c *Client) Tags(ctx context.Context, artist, title string) ([]string, error) {
	query := url.Values{
		"method": {"track.gettoptags"}, "artist": {artist}, "track": {title},
		"autocorrect": {"1"}, "format": {"json"}, "api_key": {c.key},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+"?"+query.Encode(), nil)
	if err != nil {
		return nil, errors.New("ask Last.fm: invalid request")
	}
	response, err := c.http.Do(request)
	if err != nil {
		// The full error holds the address, which holds the key.
		var failed *url.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		return nil, fmt.Errorf("ask Last.fm: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	var answer struct {
		Error   int    `json:"error"`
		Message string `json:"message"`
		Top     struct {
			Tag json.RawMessage `json:"tag"`
		} `json:"toptags"`
	}
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
		return nil, fmt.Errorf("ask Last.fm: status %d: %w", response.StatusCode, err)
	}
	if answer.Error == notFound {
		return nil, nil
	}
	if answer.Error != 0 || response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ask Last.fm: status %d: %s", response.StatusCode, answer.Message)
	}
	var tags []tag
	if json.Unmarshal(answer.Top.Tag, &tags) != nil {
		// Last.fm sends a single tag without a list.
		var only tag
		if err := json.Unmarshal(answer.Top.Tag, &only); err != nil {
			return nil, fmt.Errorf("ask Last.fm: %w", err)
		}
		tags = []tag{only}
	}
	var names []string
	for _, t := range tags[:min(len(tags), maxTags)] {
		names = append(names, t.Name)
	}
	return names, nil
}
