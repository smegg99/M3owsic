// internal/config/config.go

// Package config loads and edits the file that holds everything the user chooses.
package config

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/smegg99/s99config"
)

//go:embed schema.cue
var schema []byte

// Secret is the type of config values that never print.
type Secret = s99config.Secret

// key finds API keys of Claude and Last.fm.
var key = regexp.MustCompile(`sk-[\w-]+|\b[0-9a-f]{32}\b`)

var (
	// ErrNoConfig means the config file does not exist yet.
	ErrNoConfig = errors.New("config file does not exist")
	// ErrCookiesReadable means other users can read the cookies file.
	ErrCookiesReadable = errors.New("cookies file must be readable only by its owner")
)

// Load validates the file at path, applies defaults and expands its paths.
func Load(path string) (Config, error) {
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("%w: %s", ErrNoConfig, path)
	}
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}

	loader, err := s99config.New(schema, s99config.WithReferences(s99config.ReferenceOptions{
		ConfigDir:      filepath.Dir(path),
		KeyringService: "m3owsic",
	}))
	if err != nil {
		return Config{}, fmt.Errorf("compile config schema: %w", err)
	}
	if isBlank(body) {
		err = loader.LoadJSON(path, []byte("{}"))
	} else {
		err = loader.Load(path)
	}
	if err != nil {
		// A key in the wrong place is an invalid value, and errors quote those.
		return Config{}, fmt.Errorf("load config %s: %s", path, key.ReplaceAllString(err.Error(), "..."))
	}
	var cfg Config
	if err := loader.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode config %s: %w", path, err)
	}
	if err := cfg.resolve(); err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	return cfg, nil
}

func isBlank(body []byte) bool {
	for line := range bytes.Lines(body) {
		if line = bytes.TrimSpace(line); len(line) > 0 && line[0] != '#' {
			return false
		}
	}
	return true
}

// resolve expands paths and checks what the schema cannot express.
func (c *Config) resolve() error {
	var err error
	if c.Library, err = expand("library", c.Library); err != nil {
		return err
	}
	if c.Duplicates.Uncertain > c.Duplicates.Match {
		return errors.New("duplicates.uncertain must not be above duplicates.match")
	}
	for _, p := range c.Playlists {
		if _, err := PlaylistID(p.URL); err != nil {
			return fmt.Errorf("playlist %q: %w", p.Name, err)
		}
	}
	for name, m := range c.Mixes {
		if low, high, ranged := strings.Cut(m.Energy, "-"); ranged && low > high {
			return fmt.Errorf("mixes.%s.energy: %s is an empty range", name, m.Energy)
		}
	}
	for name, target := range c.Export {
		if target.Path, err = expand("export."+name+".path", target.Path); err != nil {
			return err
		}
		c.Export[name] = target
	}
	if c.Premium.Cookies == "" {
		return nil
	}
	if c.Premium.Browser != "" {
		return errors.New("premium: set browser or cookies, not both")
	}
	if c.Premium.Cookies, err = expand("premium.cookies", c.Premium.Cookies); err != nil {
		return err
	}
	info, err := os.Stat(c.Premium.Cookies)
	if err != nil {
		return fmt.Errorf("premium.cookies: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: chmod 600 %s", ErrCookiesReadable, c.Premium.Cookies)
	}
	return nil
}

// SignedIn reports whether songs load with an account.
func (p Premium) SignedIn() bool { return p.Browser != "" || p.Cookies != "" }

// VolumeLevels are the values of volume.level.
var VolumeLevels = []string{"off", "loud", "balanced", "quiet"}

// Target returns how loud every song should be, in LUFS. It is not on when songs keep the
// volume they came with.
func (v Volume) Target() (loudness float64, on bool) {
	loudness, on = map[string]float64{"loud": v.Loud, "balanced": v.Balanced, "quiet": v.Quiet}[v.Level]
	return loudness, on
}

func expand(key, path string) (string, error) {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("%s: %w", key, err)
		}
		return filepath.Join(home, rest), nil
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s: %q must start with / or ~/", key, path)
	}
	return filepath.Clean(path), nil
}
