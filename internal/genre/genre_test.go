// internal/genre/genre_test.go

package genre

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/library"
)

// fakeClaude answers with what reply returns and keeps every prompt.
type fakeClaude struct {
	lock     sync.Mutex // questions come at the same time
	prompts  []string
	requests []ask.Request
	reply    func(r ask.Request) (any, error)
}

func (f *fakeClaude) Ask(_ context.Context, r ask.Request, out any) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	f.prompts, f.requests = append(f.prompts, r.Prompt), append(f.requests, r)
	answer, err := f.reply(r)
	if err != nil {
		return err
	}
	body, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

type object = map[string]any

// askerFunc names every song after its number.
type askerFunc func(out any)

func (f askerFunc) Ask(_ context.Context, _ ask.Request, out any) error {
	f(out)
	var all []object
	for i := range batchSize {
		all = append(all, object{"n": i + 1, "artist": "A", "title": "T"})
	}
	body, err := json.Marshal(object{"songs": all})
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func songs(n int) (all []Song) {
	for i := range n {
		all = append(all, Song{ID: library.TrackID(1000 + i), Artist: "A", Title: fmt.Sprintf("T%d", i)})
	}
	return all
}

// describeAll answers for each song in the prompt.
func describeAll(r ask.Request) (any, error) {
	var sent []object
	if err := json.Unmarshal([]byte(r.Prompt[strings.Index(r.Prompt, "["):]), &sent); err != nil {
		return nil, err
	}
	var all []object
	for _, s := range sent {
		all = append(all, object{"n": s["n"], "styles": []string{"Riddim"}, "mood": "Dark", "energy": 5, "confidence": 0.9})
	}
	return object{"songs": all}, nil
}

func describe(t *testing.T, f *fakeClaude, all []Song) (got []library.Description) {
	t.Helper()
	err := Describe(t.Context(), f, all, func(d []library.Description) error {
		got = append(got, d...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestDescribeInBatches(t *testing.T) {
	f := &fakeClaude{reply: describeAll}
	got := describe(t, f, songs(90))
	slices.SortFunc(got, func(a, b library.Description) int { return int(a.Track - b.Track) }) // they come in any order
	if len(f.prompts) != 3 || len(got) != 90 {
		t.Fatalf("%d requests, %d descriptions", len(f.prompts), len(got))
	}
	want := library.Description{Track: 1089, Styles: []string{"Riddim"}, Mood: "dark", Energy: 5, Confidence: 0.9}
	if !reflect.DeepEqual(got[89], want) {
		t.Errorf("got %+v, want %+v", got[89], want)
	}
	if slices.ContainsFunc(f.prompts, func(p string) bool { return strings.Contains(p, `"n":1000`) || !strings.Contains(p, `"n":1,`) }) {
		t.Error("songs must be numbered from 1 in each request")
	}
}

// Claude sometimes answers for the first songs of a list and stops.
func TestLeftOutSongsAreAskedAgain(t *testing.T) {
	f := &fakeClaude{reply: func(r ask.Request) (any, error) {
		answer, err := describeAll(r)
		if all := answer.(object)["songs"].([]object); len(all) > 5 {
			answer = object{"songs": all[:1]}
		}
		return answer, err
	}}
	got := describe(t, f, songs(batchSize))
	seen := map[library.TrackID]bool{}
	for _, d := range got {
		if len(d.Styles) == 0 {
			t.Errorf("song %d has no answer", d.Track)
		}
		seen[d.Track] = true
	}
	if len(seen) != batchSize || len(got) != batchSize || len(f.prompts) > 20 {
		t.Errorf("%d songs in %d answers after %d requests", len(seen), len(got), len(f.prompts))
	}

	names := &fakeClaude{reply: func(ask.Request) (any, error) {
		return object{"songs": []object{{"n": 1, "artist": "Real", "title": "Name"}}}, nil
	}}
	fixed, err := FixNames(t.Context(), names, songs(6), nil)
	if err != nil || len(fixed) != 6 || fixed[1005] != (Names{"Real", "Name"}) {
		t.Errorf("names = %v, %v", fixed, err)
	}
}

func TestDescribeIgnoresWrongAnswers(t *testing.T) {
	f := &fakeClaude{}
	f.reply = func(ask.Request) (any, error) {
		if len(f.prompts) > 1 {
			return object{"songs": []object{{"n": 2, "styles": []string{"Techno"}, "mood": "sad", "energy": 1, "vocals": "unknown", "confidence": 1}}}, nil
		}
		return object{"songs": []object{
			{"n": 1, "styles": []string{"House", " house ", ""}, "mood": "calm", "energy": 9, "vocals": "Sung", "good_for": []string{"Party", "homework", "relax"}, "confidence": 7},
			{"n": 1, "styles": []string{"Techno"}, "mood": "sad", "energy": 1, "confidence": 1},
			{"n": 0, "styles": []string{"Techno"}, "mood": "sad", "energy": 1, "confidence": 1},
			{"n": 3, "styles": []string{"Techno"}, "mood": "sad", "energy": 1, "confidence": 1},
		}}, nil
	}
	got := describe(t, f, songs(2))
	want := []library.Description{
		{Track: 1000, Styles: []string{"House"}, Mood: "calm", Energy: 5, Vocals: "sung", GoodFor: []string{"relax", "party"}, Confidence: 1},
		{Track: 1001},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestDescribeSplitsABatchThatFails(t *testing.T) {
	for _, failure := range []error{ask.ErrTooLong, ask.ErrRefused} {
		f := &fakeClaude{reply: func(r ask.Request) (any, error) {
			if strings.Contains(r.Prompt, `"T3"`) {
				return nil, failure
			}
			return describeAll(r)
		}}
		got := describe(t, f, songs(8))
		if len(got) != 8 {
			t.Fatalf("%v: %d descriptions", failure, len(got))
		}
		for i, d := range got {
			if known := d.Confidence > 0; known != (i != 3) {
				t.Errorf("%v: song %d has confidence %v", failure, i, d.Confidence)
			}
		}
	}
	broken := errors.New("offline")
	f := &fakeClaude{reply: func(ask.Request) (any, error) { return nil, broken }}
	if err := Describe(t.Context(), f, songs(2), nil); !errors.Is(err, broken) || len(f.prompts) != 1 {
		t.Errorf("got %v after %d requests", err, len(f.prompts))
	}
}

func groups(names ...string) (all []object) {
	for i, name := range names {
		all = append(all, object{"name": name, "family": "Bass", "styles": []int{i + 1, 1}})
	}
	return all
}

var counted = []StyleCount{{"Riddim", 9}, {"Color Bass", 5}, {"House", 2}}

func TestGroup(t *testing.T) {
	f := &fakeClaude{reply: func(ask.Request) (any, error) {
		return object{"genres": groups("Dubstep", "color bass", "House", "dubstep")}, nil
	}}
	got, err := Group(t.Context(), f, counted, GroupOptions{Count: 5, Detail: "broad", Levels: 1, Keep: []string{"Color Bass"}})
	want := []library.Genre{
		{Name: "Dubstep", Styles: []string{"Riddim"}},
		{Name: "Color Bass", Styles: []string{"Color Bass"}},
		{Name: "House", Styles: []string{"House"}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	if !strings.Contains(f.prompts[0], `"Color Bass"`) || !strings.Contains(f.prompts[0], "Riddim") {
		t.Errorf("prompt = %s", f.prompts[0])
	}
	got, err = Group(t.Context(), f, counted, GroupOptions{Count: 5, Detail: "broad", Levels: 2})
	if err != nil || got[0].Family != "Bass" {
		t.Errorf("with families: %+v, %v", got, err)
	}
}

func TestGroupWithTooManyGenres(t *testing.T) {
	names := []string{"A", "B", "C"}
	f := &fakeClaude{reply: func(ask.Request) (any, error) { return object{"genres": groups(names...)}, nil }}
	if _, err := Group(t.Context(), f, counted, GroupOptions{Count: 2, Detail: "broad", Levels: 1}); err == nil || len(f.prompts) != 2 {
		t.Errorf("got %v after %d requests, want an error after 2", err, len(f.prompts))
	}
	f.reply = func(ask.Request) (any, error) {
		defer func() { names = names[:2] }()
		return object{"genres": groups(names...)}, nil
	}
	if got, err := Group(t.Context(), f, counted, GroupOptions{Count: 2, Detail: "broad", Levels: 1}); err != nil || len(got) != 2 {
		t.Errorf("got %+v, %v", got, err)
	}
}

var accepted = []library.Genre{
	{Name: "Dubstep", Styles: []string{"Riddim", "Brostep"}},
	{Name: "Future Bass", Styles: []string{"Kawaii Future Bass"}},
	{Name: "House", Styles: []string{"Deep House"}},
}

func TestAssign(t *testing.T) {
	for _, c := range []struct {
		styles []string
		more   int
		want   []string
	}{
		{[]string{"kawaii future bass", "Riddim"}, 2, []string{"Future Bass", "Dubstep"}},
		{[]string{"Riddim", "Brostep"}, 2, []string{"Dubstep"}},
		{[]string{"Riddim", "Deep House"}, 0, []string{"Dubstep"}},
		{[]string{"house"}, 2, []string{"House"}},
		{[]string{"Polka"}, 2, nil},
	} {
		if got := Assign(c.styles, accepted, c.more, narrow{}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: %v, want %v", c.styles, got, c.want)
		}
	}
}

func TestMatchStyles(t *testing.T) {
	f := &fakeClaude{reply: func(ask.Request) (any, error) {
		return object{"styles": []object{{"n": 1, "genre": 1}, {"n": 2, "genre": 0}, {"n": 3, "genre": 9}, {"n": 8, "genre": 1}}}, nil
	}}
	got, err := MatchStyles(t.Context(), f, []string{"Tearout", "Polka", "Ska"}, accepted)
	if want := map[string]string{"Tearout": "Dubstep"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestFixNames(t *testing.T) {
	f := &fakeClaude{reply: func(ask.Request) (any, error) {
		return object{"songs": []object{
			{"n": 1, "artist": "Kotori", "title": "Mintflake"},
			{"n": 2, "artist": "", "title": "X"},
			{"n": 7, "artist": "A", "title": "B"},
		}}, nil
	}}
	all := []Song{
		{ID: 5, Artist: "DubstepGutter", Title: "Kotori - Mintflake", Video: "Kotori - Mintflake [Free]"},
		{ID: 6, Artist: "Old", Title: "Name"},
	}
	got, err := FixNames(t.Context(), f, all, nil)
	if want := map[library.TrackID]Names{5: {"Kotori", "Mintflake"}, 6: {"Old", "Name"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v", got, err)
	}
	if !strings.Contains(f.prompts[0], "[Free]") {
		t.Error("the original video title was not sent")
	}
}
