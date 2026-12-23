// internal/youtube/youtube.go

// Package youtube reads playlists and downloads audio through yt-dlp.
package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/smegg99/m3owsic/internal/library"
)

var (
	// ErrRefused means YouTube is blocking requests, so further ones make it worse.
	ErrRefused = errors.New("YouTube refuses requests")
	// ErrVideo means this one video cannot be downloaded. Others can.
	ErrVideo = errors.New("video cannot be downloaded")
	// ErrNoPremium means the login does not lead to an account with Premium.
	ErrNoPremium = errors.New("the login gives no access to YouTube Premium")
)

// Item is one position of a playlist.
type Item struct {
	VideoID, Title, Channel string
	Duration                time.Duration
	Gone                    bool // deleted or private
}

// Listing is a playlist in its order. Partial means YouTube reported more entries than it sent.
type Listing struct {
	ID, Title string
	Cover     string // address of the largest image, or empty
	Items     []Item
	Partial   bool
}

// Video is what YouTube knows about one song.
type Video struct {
	ID, Title, Channel, Album, Track string
	Released                         string // YYYY-MM-DD
	Artists, Tags                    []string
	Duration                         time.Duration
	Live                             bool
	Formats                          []Format

	info []byte // the answer of yt-dlp, which Download reuses
}

// IsRelease reports whether this is an official album track with reliable fields.
func (v Video) IsRelease() bool { return v.Album != "" && v.Track != "" }

// Availability is what is known about a video that left a playlist.
type Availability int

const (
	// Unknown means the question failed, so nothing may be concluded.
	Unknown Availability = iota
	Available
	Gone
)

// Login is where the cookies of a Premium account are: a browser as in Browser.Source, or
// a cookies.txt. Without both, yt-dlp is a guest.
type Login struct{ Browser, Cookies string }

// Client runs one yt-dlp program.
type Client struct {
	program string
	login   Login
}

// New returns a client for the yt-dlp at this path or name.
func New(program string, login Login) *Client { return &Client{program, login} }

// premiumSignal is what yt-dlp says with -v when the account has Premium.
const premiumSignal = "Detected YouTube Premium subscription"

var videoID = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// List reads a whole playlist without opening its videos.
func (c *Client) List(ctx context.Context, playlistID string) (Listing, error) {
	out, err := c.run(ctx, "--flat-playlist", "-J",
		"--extractor-args", "youtube:raise_incomplete_data=1", "--", "https://www.youtube.com/playlist?list="+playlistID)
	if err != nil {
		return Listing{}, fmt.Errorf("list playlist %s: %w", playlistID, err)
	}
	var answer struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Count  int    `json:"playlist_count"`
		Covers []struct {
			URL   string `json:"url"`
			Width int    `json:"width"`
		} `json:"thumbnails"`
		Entries []struct {
			ID       string  `json:"id"`
			Title    string  `json:"title"`
			Channel  string  `json:"channel"`
			Duration float64 `json:"duration"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(out, &answer); err != nil {
		return Listing{}, fmt.Errorf("list playlist %s: %w", playlistID, err)
	}
	if answer.ID != playlistID {
		return Listing{}, fmt.Errorf("list playlist %s: yt-dlp returned %q", playlistID, answer.ID)
	}
	list := Listing{ID: answer.ID, Title: library.Printable(answer.Title)}
	largest := -1
	for _, c := range answer.Covers {
		if c.Width > largest {
			largest, list.Cover = c.Width, c.URL
		}
	}
	for _, e := range answer.Entries {
		if e.ID == "" {
			continue
		}
		list.Items = append(list.Items, Item{
			VideoID: e.ID, Title: library.Printable(e.Title), Channel: library.Printable(e.Channel), Duration: seconds(e.Duration),
			Gone: e.Title == "[Deleted video]" || e.Title == "[Private video]",
		})
	}
	// Without a count nobody can say that this is everything.
	list.Partial = answer.Count > len(list.Items) || (answer.Count == 0 && len(list.Items) > 0)
	return list, nil
}

// coverLimit is far above the size of any cover.
const coverLimit = 20 << 20

var web = http.Client{Timeout: 20 * time.Second}

// Cover downloads the image of a playlist.
func (*Client) Cover(ctx context.Context, address string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("download cover: %w", err)
	}
	response, err := web.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download cover: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download cover: status %d", response.StatusCode)
	}
	image, err := io.ReadAll(io.LimitReader(response.Body, coverLimit))
	if err != nil {
		return nil, fmt.Errorf("download cover: %w", err)
	}
	return image, nil
}

func seconds(s float64) time.Duration {
	return time.Duration(s*1000) * time.Millisecond
}

// Video reads the details and formats of one video. With a login it returns ErrNoPremium
// when that stopped working, so nobody gets standard quality without knowing.
func (c *Client) Video(ctx context.Context, id string) (Video, error) {
	if !videoID.MatchString(id) {
		return Video{}, fmt.Errorf("%w: %q is not a video ID", ErrVideo, id)
	}
	if c.login != (Login{}) {
		v, err := c.look(ctx, id, "--extractor-args", quick)
		if err == nil && len(v.Formats) > 0 || errors.Is(err, ErrRefused) || ctx.Err() != nil {
			return v, err
		}
	}
	return c.look(ctx, id)
}

// quick asks only YouTube Music, which has every format for an account. That takes about
// 3 seconds instead of 5. A few videos open only with the other clients of yt-dlp.
const quick = "youtube:player_client=web_music;player_skip=configs"

func (c *Client) look(ctx context.Context, id string, options ...string) (Video, error) {
	args := append([]string{"-v", "-J"}, options...)
	out, log, err := c.runLogged(ctx, append(args, "--", "https://music.youtube.com/watch?v="+id)...)
	if err != nil {
		return Video{}, fmt.Errorf("read video %s: %w", id, err)
	}
	var answer struct {
		ID         string   `json:"id"`
		Title      string   `json:"title"`
		Channel    string   `json:"channel"`
		Album      string   `json:"album"`
		Track      string   `json:"track"`
		Artists    []string `json:"artists"`
		Tags       []string `json:"tags"`
		Released   string   `json:"release_date"`
		Uploaded   string   `json:"upload_date"`
		Duration   float64  `json:"duration"`
		LiveStatus string   `json:"live_status"`
		Formats    []struct {
			ID    string  `json:"format_id"`
			Audio string  `json:"acodec"`
			Video string  `json:"vcodec"`
			Rate  float64 `json:"abr"`
		} `json:"formats"`
	}
	if err := json.Unmarshal(out, &answer); err != nil {
		return Video{}, fmt.Errorf("read video %s: %w", id, err)
	}
	if answer.ID != id {
		return Video{}, fmt.Errorf("%w: yt-dlp returned no details for %s", ErrVideo, id)
	}
	v := Video{
		ID: id, Title: library.Printable(answer.Title), Channel: library.Printable(answer.Channel),
		Album: library.Printable(answer.Album), Track: library.Printable(answer.Track),
		Artists: printable(answer.Artists), Tags: printable(answer.Tags), Duration: seconds(answer.Duration),
		Live: answer.LiveStatus == "is_live" || answer.LiveStatus == "is_upcoming", info: out,
	}
	for _, date := range []string{answer.Released, answer.Uploaded} {
		if day, err := time.Parse("20060102", date); err == nil {
			v.Released = day.Format(time.DateOnly)
			break
		}
	}
	for _, f := range answer.Formats {
		if codec := codecName(f.Audio); codec != "" && f.Video == "none" && f.Rate > 0 {
			v.Formats = append(v.Formats, Format{ID: f.ID, Codec: codec, Bitrate: int(f.Rate + 0.5)})
		}
	}
	// Some videos have no better audio, also with Premium.
	better := slices.ContainsFunc(v.Formats, func(f Format) bool { return f.Bitrate >= PremiumBitrate })
	if c.login != (Login{}) && !better && !strings.Contains(log, premiumSignal) {
		return v, ErrNoPremium
	}
	return v, nil
}

func printable(texts []string) (clean []string) {
	for _, text := range texts {
		clean = append(clean, library.Printable(text))
	}
	return clean
}

// Download fetches one format and the largest working thumbnail into dir.
// The thumbnail path is empty when the video has none.
func (c *Client) Download(ctx context.Context, v Video, f Format, dir string) (audio, thumb string, err error) {
	info := filepath.Join(dir, "info.json")
	if err := os.WriteFile(info, v.info, 0o600); err != nil {
		return "", "", fmt.Errorf("download %s: %w", v.ID, err)
	}
	_, err = c.run(ctx, "--load-info-json", info, "-f", f.ID, "--write-thumbnail", "--no-progress",
		"-o", filepath.Join(strings.ReplaceAll(dir, "%", "%%"), "%(id)s.%(ext)s"))
	if err != nil {
		return "", "", fmt.Errorf("download %s: %w", v.ID, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return "", "", fmt.Errorf("download %s: %w", v.ID, err)
	}
	for _, file := range files {
		path := filepath.Join(dir, file.Name())
		switch filepath.Ext(file.Name()) {
		case ".webm", ".m4a", ".mp4", ".opus":
			audio = path
		case ".webp", ".jpg", ".png":
			thumb = path
		}
	}
	if audio == "" {
		return "", "", fmt.Errorf("%w: yt-dlp saved no audio for %s", ErrVideo, v.ID)
	}
	return audio, thumb, nil
}

// Probe asks whether a video still exists.
func (c *Client) Probe(ctx context.Context, id string) Availability {
	_, err := c.Video(ctx, id)
	var failed *programError
	switch {
	case err == nil:
		return Available
	case !errors.As(err, &failed) || !errors.Is(err, ErrVideo):
		return Unknown
	case strings.Contains(failed.message, "confirm your age"), strings.Contains(failed.message, "Premieres in"):
		return Available
	default:
		return Gone
	}
}

// programError is the reason yt-dlp gave for a failure.
type programError struct {
	kind    error // one of the errors above, or nil for network and program errors
	message string
}

func (e *programError) Error() string { return e.message }
func (e *programError) Unwrap() error { return e.kind }

// reasons maps parts of yt-dlp's messages to what they mean for the sync.
var reasons = []struct {
	text string
	kind error
}{
	// A rate limit can also say "Video unavailable", so refusals come first.
	{"try again later", ErrRefused},
	{"rate-limited", ErrRefused},
	{"not a bot", ErrRefused},
	{"HTTP Error 429", ErrRefused},
	{"cookies database", ErrNoPremium}, // the profile of the browser is gone
	{"confirm your age", ErrVideo},
	{"video is unavailable", ErrVideo},
	{"Video unavailable", ErrVideo},
	{"Private video", ErrVideo},
	{"has been removed", ErrVideo},
	{"has been terminated", ErrVideo},
	{"available in your country", ErrVideo},
	{"no longer available", ErrVideo},
	{"video is not available", ErrVideo},
	{"members-only", ErrVideo},
	{"Premieres in", ErrVideo},
}

// source is the part of an error text that repeats where yt-dlp was.
var source = regexp.MustCompile(`^\[[a-z:]+\] (?:[\w-]+: )?`)

// readable leaves out the ID, which the caller names, and the advice about options of yt-dlp.
func readable(text string) string {
	text, _, _ = strings.Cut(source.ReplaceAllString(text, ""), " Use --cookies")
	return library.Printable(text)
}

func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	out, _, err := c.runLogged(ctx, args...)
	return out, err
}

func (c *Client) runLogged(ctx context.Context, args ...string) (answer []byte, log string, err error) {
	options := []string{"--ignore-config", "--no-warnings", "--socket-timeout", "30"}
	switch {
	case c.login.Browser != "":
		// The browser keeps its login valid, and yt-dlp only reads it.
		options = append(options, "--cookies-from-browser", c.login.Browser)
	case c.login.Cookies != "":
		// yt-dlp writes into the file, and several can run at the same time.
		own, err := copyCookies(c.login.Cookies)
		if err != nil {
			return nil, "", err
		}
		defer func() { _ = os.Remove(own) }()
		options = append(options, "--cookies", own)
	}
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, c.program, append(options, args...)...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	if err == nil {
		return out.Bytes(), errOut.String(), nil
	}
	failed := &programError{message: err.Error()}
	for line := range strings.Lines(errOut.String()) {
		if text, ok := strings.CutPrefix(line, "ERROR: "); ok {
			failed.message = readable(text)
		}
	}
	for _, reason := range reasons {
		if strings.Contains(failed.message, reason.text) {
			failed.kind = reason.kind
			break
		}
	}
	return nil, "", failed
}

// copyCookies returns a copy that only the user can read.
func copyCookies(path string) (string, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read cookies: %w", err)
	}
	file, err := os.CreateTemp("", "m3owsic-*")
	if err != nil {
		return "", fmt.Errorf("copy cookies: %w", err)
	}
	_, err = file.Write(body)
	if err = errors.Join(err, file.Close()); err != nil {
		return "", errors.Join(fmt.Errorf("copy cookies: %w", err), os.Remove(file.Name()))
	}
	return file.Name(), nil
}
