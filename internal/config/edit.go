// internal/config/edit.go

package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	// ErrPlaylistExists means the config already tracks this link or name.
	ErrPlaylistExists = errors.New("playlist is already in the config")
	// ErrNoPlaylist means no tracked playlist has this name.
	ErrNoPlaylist = errors.New("no such playlist in the config")
	// ErrLayout means the file is written in a way that cannot be edited safely.
	ErrLayout = errors.New("cannot edit this config, change it by hand")
	// ErrPlaylistURL means the link does not name a YouTube playlist.
	ErrPlaylistURL = errors.New("not a YouTube playlist link")
)

var listID = regexp.MustCompile(`^[A-Za-z0-9_-]{2,}$`)

// PlaylistID returns the list ID of a YouTube or YouTube Music link.
func PlaylistID(link string) (string, error) {
	parsed, err := url.Parse(link)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrPlaylistURL, link)
	}
	host := strings.TrimPrefix(strings.TrimPrefix(parsed.Hostname(), "www."), "music.")
	id := parsed.Query().Get("list")
	if host != "youtube.com" || !listID.MatchString(id) {
		return "", fmt.Errorf("%w: %s", ErrPlaylistURL, link)
	}
	return id, nil
}

// WriteNew creates a config file and refuses to replace one.
func WriteNew(path, library string, login Premium) error {
	var body bytes.Buffer
	body.WriteString("# M3owsic settings\n\nlibrary: " + scalar(library) + "\n")
	if login.SignedIn() {
		body.WriteString("\n" + strings.Join(login.lines(), "\n") + "\n")
	}
	body.WriteString("\nplaylists: []\n")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config folder: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create config: %w", err)
	}
	_, err = file.Write(body.Bytes())
	return errors.Join(err, file.Close())
}

func (p Premium) lines() []string {
	if p.Browser != "" {
		return []string{"premium:", "  browser: " + scalar(p.Browser)}
	}
	return []string{"premium:", "  cookies: " + scalar(p.Cookies)}
}

// SetLogin replaces the part premium and leaves every other line as it was.
func SetLogin(path string, login Premium) error {
	doc, err := parse(path)
	if err != nil {
		return err
	}
	if key, value := doc.part("premium"); key == nil {
		doc.lines = append(append(doc.lines, ""), login.lines()...)
	} else {
		doc.lines = slices.Replace(doc.lines, key.Line-1, max(key.Line, lastLine(value)), login.lines()...)
	}
	after, err := parseBody(path, doc.body())
	if err != nil {
		return fmt.Errorf("%w: %s", ErrLayout, path)
	}
	var written struct {
		Premium struct{ Browser, Cookies string }
	}
	if err := after.root.Decode(&written); err != nil || written.Premium != (struct{ Browser, Cookies string }{login.Browser, login.Cookies}) {
		return fmt.Errorf("%w: %s", ErrLayout, path)
	}
	return doc.save(doc.links())
}

// SetVolume chooses a level and leaves every other line as it was.
func SetVolume(path, level string) error {
	doc, err := parse(path)
	if err != nil {
		return err
	}
	key, value := doc.part("volume")
	done := true
	switch {
	case key == nil:
		doc.lines = append(doc.lines, "", "volume:", "  level: "+scalar(level))
	case value.Kind == yaml.ScalarNode && value.Value == "":
		doc.lines = slices.Insert(doc.lines, key.Line, "  level: "+scalar(level))
	default:
		if at := slices.IndexFunc(value.Content, func(n *yaml.Node) bool { return n.Value == "level" }); at >= 0 {
			done = doc.replace(value.Content[at+1], level)
		} else if done = value.Style&yaml.FlowStyle == 0; done {
			doc.lines = slices.Insert(doc.lines, key.Line, strings.Repeat(" ", value.Column-1)+"level: "+scalar(level))
		}
	}
	var written struct{ Volume struct{ Level string } }
	if after, err := parseBody(path, doc.body()); !done || err != nil || after.root.Decode(&written) != nil || written.Volume.Level != level {
		return fmt.Errorf("%w: %s", ErrLayout, path)
	}
	return doc.save(doc.links())
}

// lastLine is where a value ends, counted from 1.
func lastLine(value *yaml.Node) int {
	last := value.Line
	for _, child := range value.Content {
		last = max(last, lastLine(child))
	}
	return last
}

// AddPlaylist appends a playlist and leaves every other line as it was.
func AddPlaylist(path, name, link string) error {
	id, err := PlaylistID(link)
	if err != nil {
		return err
	}
	doc, err := parse(path)
	if err != nil {
		return err
	}
	for _, item := range doc.items() {
		have, _ := PlaylistID(item.url)
		if have == id || strings.EqualFold(item.name, name) {
			return fmt.Errorf("%w: %s", ErrPlaylistExists, item.name)
		}
	}
	want := append(doc.links(), [2]string{name, link})
	doc.add(name, link)
	return doc.save(want)
}

// RemovePlaylist deletes the playlist with this ID and the comment directly above it.
func RemovePlaylist(path, id string) error {
	doc, err := parse(path)
	if err != nil {
		return err
	}
	items := doc.items()
	at := slices.IndexFunc(items, func(i item) bool {
		have, err := PlaylistID(i.url)
		return err == nil && have == id
	})
	if at < 0 {
		return fmt.Errorf("%w: %s", ErrNoPlaylist, id)
	}
	want := slices.Delete(doc.links(), at, at+1)
	if doc.list.Style&yaml.FlowStyle != 0 {
		doc.list.Content = slices.Delete(doc.list.Content, at, at+1)
		doc.encode()
		return doc.save(want)
	}
	doc.lines = slices.Delete(doc.lines, items[at].first, items[at].last+1)
	if len(items) == 1 {
		line := doc.key.Line - 1
		colon := strings.Index(doc.lines[line], ":") + 1
		doc.lines[line] = doc.lines[line][:colon] + " []" + doc.lines[line][colon:]
	}
	return doc.save(want)
}

// RenamePlaylist gives the playlist with this ID another name, also where an export
// includes it.
func RenamePlaylist(path, id, name string) error {
	doc, err := parse(path)
	if err != nil {
		return err
	}
	items, want := doc.items(), doc.links()
	at := -1
	for i, item := range items {
		have, _ := PlaylistID(item.url)
		if have == id {
			at = i
		} else if strings.EqualFold(item.name, name) {
			return fmt.Errorf("%w: %s", ErrPlaylistExists, item.name)
		}
	}
	if at < 0 {
		return fmt.Errorf("%w: %s", ErrNoPlaylist, id)
	}
	want[at][0] = name
	return doc.rename(append(doc.included("playlist:", items[at].name), items[at].nameNode), "playlist:", items[at].name, name, want)
}

// RenameMix follows the new name of a saved mix where an export includes it.
func RenameMix(path, old, name string) error {
	doc, err := parse(path)
	if err != nil {
		return err
	}
	places := doc.included("mix:", old)
	if len(places) == 0 {
		return nil
	}
	return doc.rename(places, "mix:", old, name, doc.links())
}

// included finds a name in the exports, with or without the prefix of its kind.
func (d *document) included(prefix, name string) (places []*yaml.Node) {
	_, targets := d.part("export")
	if targets == nil {
		return nil
	}
	for i := 1; i < len(targets.Content); i += 2 {
		target := targets.Content[i]
		for j := 0; j+1 < len(target.Content); j += 2 {
			if target.Content[j].Value != "include" {
				continue
			}
			for _, entry := range target.Content[j+1].Content {
				if strings.EqualFold(strings.TrimPrefix(entry.Value, prefix), name) {
					places = append(places, entry)
				}
			}
		}
	}
	return places
}

// rename changes the old name in these values, which can follow a prefix, and saves the file.
func (d *document) rename(places []*yaml.Node, prefix, old, name string, want [][2]string) error {
	// From the end, because a new name moves what follows it on the same line.
	slices.SortFunc(places, func(a, b *yaml.Node) int {
		return cmp.Or(b.Line-a.Line, b.Column-a.Column)
	})
	for _, place := range places {
		text := name
		if !strings.EqualFold(place.Value, old) {
			text = prefix + name
		}
		if !d.replace(place, text) {
			return fmt.Errorf("%w: %s", ErrLayout, d.path)
		}
	}
	return d.save(want)
}

// replace writes another text in the place of a value. It reports false for a value that
// does not end on its line.
func (d *document) replace(value *yaml.Node, text string) bool {
	line, from := []rune(d.lines[value.Line-1]), value.Column-1
	quote := map[yaml.Style]rune{yaml.DoubleQuotedStyle: '"', yaml.SingleQuotedStyle: '\''}[value.Style]
	to := from + len([]rune(value.Value))
	if quote != 0 {
		for to = from + 1; to < len(line) && (line[to] != quote || quote == '\'' && to+1 < len(line) && line[to+1] == quote); to++ {
			if line[to] == quote || quote == '"' && line[to] == '\\' {
				to++ // the character after it belongs to the text
			}
		}
		to++
	}
	if to > len(line) || quote == 0 && string(line[from:to]) != value.Value {
		return false
	}
	written := scalar(text)
	if strings.ContainsAny(written, ",[]{}") && !strings.HasPrefix(written, "'") {
		written = fmt.Sprintf("%q", text) // these end a value in a list on one line
	}
	d.lines[value.Line-1] = string(line[:from]) + written + string(line[to:])
	return true
}

// document edits lines in place, because re-encoding YAML drops blank lines.
type document struct {
	path      string
	lines     []string
	root      yaml.Node
	key, list *yaml.Node // nil when the file has no playlists key
}

// item is one playlist and its first and last line, counted from 0.
type item struct {
	name, url   string
	nameNode    *yaml.Node
	first, last int
}

func parse(path string) (*document, error) {
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNoConfig, path)
	}
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return parseBody(path, body)
}

func parseBody(path string, body []byte) (*document, error) {
	doc := &document{path: path}
	if len(body) > 0 {
		doc.lines = strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
	}
	if err := yaml.Unmarshal(body, &doc.root); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	doc.key, doc.list = doc.part("playlists")
	return doc, nil
}

// part finds a key at the top of the file. Both are nil without it.
func (d *document) part(name string) (key, value *yaml.Node) {
	if len(d.root.Content) == 0 {
		return nil, nil
	}
	top := d.root.Content[0]
	for i := 0; i+1 < len(top.Content); i += 2 {
		if top.Content[i].Value == name {
			return top.Content[i], top.Content[i+1]
		}
	}
	return nil, nil
}

func (d *document) body() []byte { return []byte(strings.Join(d.lines, "\n") + "\n") }

func (d *document) items() []item {
	if d.list == nil {
		return nil
	}
	items := make([]item, 0, len(d.list.Content))
	for _, node := range d.list.Content {
		found := item{first: node.Line - 1, last: node.Line - 1}
		if node.HeadComment != "" {
			found.first -= strings.Count(node.HeadComment, "\n") + 1
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			value := node.Content[i+1]
			found.last = max(found.last, value.Line-1)
			switch node.Content[i].Value {
			case "name":
				found.name, found.nameNode = value.Value, value
			case "url":
				found.url = value.Value
			}
		}
		items = append(items, found)
	}
	return items
}

// links returns the name and link of every playlist.
func (d *document) links() (all [][2]string) {
	for _, item := range d.items() {
		all = append(all, [2]string{item.name, item.url})
	}
	return all
}

func (d *document) add(name, link string) {
	entry := func(indent string) []string {
		return []string{indent + "- name: " + scalar(name), indent + "  url: " + scalar(link)}
	}
	items := d.items()
	switch {
	case d.key == nil:
		if len(d.lines) > 0 {
			d.lines = append(d.lines, "")
		}
		d.lines = append(append(d.lines, "playlists:"), entry("  ")...)
	case len(items) == 0:
		line := d.key.Line - 1
		d.lines[line] = strings.Replace(d.lines[line], " []", "", 1)
		d.lines = slices.Insert(d.lines, line+1, entry("  ")...)
	case d.list.Style&yaml.FlowStyle != 0:
		added := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle}
		for _, text := range []string{"name", name, "url", link} {
			added.Content = append(added.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: text})
		}
		d.list.Content = append(d.list.Content, added)
		d.encode()
	default:
		indent := strings.Repeat(" ", d.list.Column-1)
		d.lines = slices.Insert(d.lines, items[len(items)-1].last+1, entry(indent)...)
	}
}

// encode rewrites the whole file from its nodes, for lists written on one line.
func (d *document) encode() {
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	// A tree that was just parsed always encodes.
	_ = enc.Encode(&d.root)
	d.lines = strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
}

// save replaces the file when it reads back as want. An unusual layout can defeat the
// line edits, and a broken config would stop every command.
func (d *document) save(want [][2]string) error {
	info, err := os.Stat(d.path)
	if err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	// Follow a symlink, so a config kept in a dotfiles folder stays linked.
	target, err := filepath.EvalSymlinks(d.path)
	if err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	body := d.body()
	if after, err := parseBody(d.path, body); err != nil || !slices.Equal(after.links(), want) {
		return fmt.Errorf("%w: %s", ErrLayout, d.path)
	}
	next := target + ".new"
	if err := os.WriteFile(next, body, info.Mode().Perm()); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	if err := os.Rename(next, target); err != nil {
		return errors.Join(fmt.Errorf("save config: %w", err), os.Remove(next))
	}
	return nil
}

// scalar quotes text only when YAML would read it as something else.
func scalar(text string) string {
	out, err := yaml.Marshal(text)
	if err != nil || bytes.Count(out, []byte("\n")) > 1 {
		return fmt.Sprintf("%q", text)
	}
	return strings.TrimSuffix(string(out), "\n")
}
