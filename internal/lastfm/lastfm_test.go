// internal/lastfm/lastfm_test.go

package lastfm

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func client(t *testing.T, status int, reply string) *Client {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("artist") != "A & B" || q.Get("track") != "T?" || q.Get("api_key") != "secret" {
			t.Errorf("query = %v", q)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(s.Close)
	c := New("secret")
	c.url = s.URL
	return c
}

func TestTags(t *testing.T) {
	many := strings.Repeat(`{"name":"riddim","count":9},`, 9) + `{"name":"dubstep","count":1}`
	for name, c := range map[string]struct {
		status int
		reply  string
		want   []string
	}{
		"tags":         {200, `{"toptags":{"tag":[{"name":"riddim","count":100},{"name":"dubstep","count":50}]}}`, []string{"riddim", "dubstep"}},
		"one tag":      {200, `{"toptags":{"tag":{"name":"riddim","count":100}}}`, []string{"riddim"}},
		"at most 8":    {200, `{"toptags":{"tag":[` + many + `]}}`, []string{"riddim", "riddim", "riddim", "riddim", "riddim", "riddim", "riddim", "riddim"}},
		"none":         {200, `{"toptags":{"tag":[]}}`, nil},
		"unknown song": {404, `{"error":6,"message":"Track not found"}`, nil},
	} {
		got, err := client(t, c.status, c.reply).Tags(t.Context(), "A & B", "T?")
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}

func TestErrorsNeverShowTheKey(t *testing.T) {
	_, err := client(t, 403, `{"error":10,"message":"Invalid API key"}`).Tags(t.Context(), "A & B", "T?")
	if err == nil || !strings.Contains(err.Error(), "Invalid API key") {
		t.Errorf("got %v", err)
	}
	c := New("secret")
	c.url = "http://127.0.0.1:1"
	if _, err := c.Tags(t.Context(), "A & B", "T?"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("got %v", err)
	}
}
