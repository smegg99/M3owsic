// internal/cli/sweep_test.go

package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smegg99/m3owsic/internal/app"
	"github.com/smegg99/m3owsic/internal/library"
)

// fakeAPI answers like the Claude API. Every song is Riddim, and the second song of
// each question is uncertain. A calm mix holds the second song and then the first.
func fakeAPI(t *testing.T) (requests *int) {
	t.Helper()
	requests = new(int)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*requests++
		body := new(bytes.Buffer)
		_, _ = body.ReadFrom(r.Body)
		reply := `{"genres":[{"name":"Dubstep","family":"Bass","styles":[1]},{"name":"House","family":"Bass","styles":[2]}]}`
		if strings.Contains(body.String(), "Describe these songs") {
			reply = `{"songs":[{"n":1,"styles":["Riddim"],"mood":"dark","energy":5,"confidence":0.9},
				{"n":2,"styles":["Deep House"],"mood":"calm","energy":2,"confidence":0.3}]}`
		}
		if strings.Contains(body.String(), "Description: calm") {
			reply = `{"songs":[2,1]}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "m", "stop_reason": "end_turn",
			"content": []any{map[string]any{"type": "text", "text": reply}},
			"usage":   map[string]any{"input_tokens": 1, "output_tokens": 1},
		})
	}))
	t.Cleanup(s.Close)
	t.Setenv("ANTHROPIC_BASE_URL", s.URL)
	t.Setenv("ANTHROPIC_API_KEY", "key")
	return requests
}

func TestSweepWithoutAccess(t *testing.T) {
	synced(t)
	refused(t, 1, "ant auth login", "sweep", "--yes")
}

func TestSweepChecksItsFlags(t *testing.T) {
	synced(t)
	requests := fakeAPI(t)
	refused(t, 2, "2-60", "sweep", "--genres", "1", "--yes")
	refused(t, 2, "balanced", "sweep", "--detail", "wide", "--yes")
	refused(t, 2, "1, 2", "sweep", "--levels", "3", "--yes")
	if *requests != 0 {
		t.Errorf("%d paid requests for wrong commands", *requests)
	}
}

func TestSweepForAnAgent(t *testing.T) {
	home := synced(t)
	requests := fakeAPI(t)
	playlist := filepath.Join(home, "music/Genres/Dubstep.m3u8")

	first := answer[sweepJSON](t, "sweep")
	if first.Accepted || len(first.Genres) != 2 || first.Genres[0].Songs != 1 || len(first.Review) != 1 || exists(playlist) {
		t.Fatalf("proposal = %+v, playlist exists = %v", first, exists(playlist))
	}
	done := answer[sweepJSON](t, "sweep", "--yes")
	if !done.Accepted || *requests != 2 {
		t.Errorf("accepted = %v after %d requests, want the proposal that was shown", done.Accepted, *requests)
	}
	body, err := os.ReadFile(playlist)
	if err != nil || !strings.Contains(string(body), "../Library/Kanro/Insomnia.opus") {
		t.Errorf("genre playlist, %v:\n%s", err, body)
	}
	if again := answer[resultJSON](t, "sync"); len(again.Added)+len(again.Unwanted) != 0 || len(again.Problems) != 1 || again.Problems[0].Kind != "review" {
		t.Errorf("sync after a sweep = %+v", again)
	}

	waiting := answer[[]songJSON](t, "review")
	if len(waiting) != 1 || waiting[0].Title != "Flowers" || waiting[0].Mood != "calm" {
		t.Fatalf("review = %+v", waiting)
	}
	must(t, "edit", "flowers", "--genre", "House")
	if waiting = answer[[]songJSON](t, "review"); len(waiting) != 0 {
		t.Errorf("review after the edit = %+v", waiting)
	}
}

// Claude can take minutes, so only the end of a sweep needs the library for itself.
func TestSweepAsksWhileOthersWork(t *testing.T) {
	home := synced(t)
	fakeAPI(t)
	a, err := app.Open(t.Context(), configOf(home))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	release, err := a.Lock()
	if err != nil {
		t.Fatal(err)
	}
	must(t, "sweep")
	refused(t, 1, "another m3owsic", "sweep", "--yes")
	release()
	must(t, "sweep", "--yes")
}

func TestSweepForAPerson(t *testing.T) {
	home := synced(t)
	fakeAPI(t)
	if _, out := must(t, "sweep"); !strings.Contains(out, "2 songs, about 0.01 USD") || !strings.Contains(out, "Nothing changed") || exists(filepath.Join(home, "music/Genres")) {
		t.Errorf("a sweep without --yes:\n%s", out)
	}
	if _, out := must(t, "sweep", "--yes"); strings.Contains(out, "USD") || !strings.Contains(out, "m3owsic review") {
		t.Errorf("a sweep with --yes:\n%s", out)
	}
	if _, out := must(t, "review"); !strings.Contains(out, "Kanro - Flowers │ House") {
		t.Errorf("review:\n%s", out)
	}
}

func TestANewListIsNotFree(t *testing.T) {
	synced(t)
	fakeAPI(t)
	must(t, "sweep")
	if _, out := must(t, "sweep", "--genres", "3"); !strings.Contains(out, "at most 0.01 USD") {
		t.Errorf("another list without a price:\n%s", out)
	}
	if _, out := must(t, "sweep", "--genres", "3", "--yes"); strings.Contains(out, "USD") {
		t.Errorf("the stored list costs nothing:\n%s", out)
	}
}

func TestGenresComeFromTheList(t *testing.T) {
	synced(t)
	fakeAPI(t)
	must(t, "sweep", "--yes")
	if song := answer[songJSON](t, "edit", "flowers", "--genre", "dubstp", "--secondary", "HOUSE"); strings.Join(song.Genres, "|") != "Dubstep|House" {
		t.Errorf("genres = %v", song.Genres)
	}
	refused(t, 2, "Closest: Dubstep, House", "edit", "flowers", "--genre", "Polka")
	must(t, "edit", "flowers", "--genre", "Polka", "--new-genre")
	if song := answer[songJSON](t, "edit", "insomnia", "--genre", "polka"); song.Genres[0] != "Polka" {
		t.Errorf("a new genre is not in the list: %v", song.Genres)
	}
}

func TestSongWithoutAFittingGenreCanBeDismissed(t *testing.T) {
	song := library.Track{GenreState: library.GenreAuto}
	none := ""
	songEdit{genre: &none}.apply(&song)
	if song.GenreState != library.GenreByPerson || len(library.NeedReview([]library.Track{song})) != 0 {
		t.Errorf("state = %s", song.GenreState)
	}
}

func TestRecheckSortsUncertainSongsAgain(t *testing.T) {
	synced(t)
	requests := fakeAPI(t)
	refused(t, 1, "sweep first", "recheck", "--yes")
	must(t, "sweep", "--yes")
	refused(t, 2, "claude-fable-5-2", "recheck", "--model", "gpt", "--yes")
	refused(t, 2, "--yes", "recheck", "--model", "claude-fable-5-2")

	before := *requests
	done := answer[recheckJSON](t, "recheck", "--yes")
	if done.Checked != 1 || done.Asked != 0 || *requests != before {
		t.Errorf("the same model was paid again: %+v", done)
	}
	done = answer[recheckJSON](t, "recheck", "--model", "claude-fable-5-2", "--yes")
	if done.Checked != 1 || done.Asked != 1 || *requests != before+1 {
		t.Errorf("%+v, %d requests", done, *requests-before)
	}
	done = answer[recheckJSON](t, "recheck", "--model", "claude-fable-5-2", "--all", "--yes")
	if done.Checked != 2 || done.Asked != 1 {
		t.Errorf("all songs: %+v", done)
	}
}
