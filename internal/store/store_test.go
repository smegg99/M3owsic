// internal/store/store_test.go

package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/smegg99/m3owsic/internal/library"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "data", "m3owsic.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func inTx(t *testing.T, s *Store, fn func(*Tx) error) {
	t.Helper()
	if err := s.InTx(t.Context(), fn); err != nil {
		t.Fatal(err)
	}
}

func sample(path string) library.Track {
	at := time.UnixMilli(1_790_000_000_123).UTC()
	return library.Track{
		Artist: "Alohaii", Title: "Mizu!", Album: "Mizu!", Released: "2020-07-15",
		Duration: 219 * time.Second, Path: path, Codec: "opus", Bitrate: 140,
		Fingerprint: []uint32{1, 0xffffffff, 42}, Size: 99, ModTime: at,
		State: library.Active, StateAt: at, AddedAt: at, Names: library.NameFinal,
		Genres: []string{"Future Bass", "Dubstep"}, Mood: "dreamy", Energy: 3,
		Vocals: "sung", GoodFor: []string{"relax", "driving"}, Tempo: 128, Loudness: -6.5, Peak: 1.2, Gain: -7.5,
		Confidence: 0.5, GenreState: library.GenreAuto,
	}
}

func TestTrackRoundTrip(t *testing.T) {
	s := open(t)
	want := sample("Library/A/T.opus")
	inTx(t, s, func(tx *Tx) error { return tx.SaveTrack(&want) })
	if want.ID == 0 {
		t.Fatal("SaveTrack did not set the ID")
	}
	want.Genres, want.GoodFor, want.Tempo = []string{"Dubstep"}, nil, library.NoBeat
	want.State, want.DuplicateOf = library.Duplicate, 9
	inTx(t, s, func(tx *Tx) error { return tx.SaveTrack(&want) })

	inTx(t, s, func(tx *Tx) error {
		got, err := tx.Track(want.ID)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("track = %+v\nwant    %+v", got, want)
		}
		active, err := tx.Tracks(library.Active)
		if len(active) != 0 {
			t.Errorf("active tracks = %+v, want none", active)
		}
		return err
	})
}

func TestTwoTracksCannotShareAPath(t *testing.T) {
	s := open(t)
	first, second := sample("Library/A/T.opus"), sample("Library/A/T.opus")
	inTx(t, s, func(tx *Tx) error { return tx.SaveTrack(&first) })
	if err := s.InTx(t.Context(), func(tx *Tx) error { return tx.SaveTrack(&second) }); err == nil {
		t.Error("the second track with the same path was saved")
	}
}

func TestSourceOfTrack(t *testing.T) {
	s := open(t)
	track := sample("Library/A/T.opus")
	inTx(t, s, func(tx *Tx) error {
		return errors.Join(
			tx.SaveTrack(&track),
			tx.SaveSource(library.Source{VideoID: "a", Track: track.ID}),
			tx.SaveSource(library.Source{VideoID: "a", Track: track.ID, Gone: true, Title: "T", Channel: "C", Tags: []string{"x"}}),
		)
	})
	inTx(t, s, func(tx *Tx) error {
		got, err := tx.SourceOf(track.ID)
		if want := (library.Source{VideoID: "a", Track: track.ID, Gone: true, Title: "T", Channel: "C", Tags: []string{"x"}}); !reflect.DeepEqual(got, want) {
			t.Errorf("source = %+v, want %+v", got, want)
		}
		if _, missing := tx.Source("zzz"); !errors.Is(missing, ErrNotFound) {
			t.Errorf("unknown video: error = %v, want ErrNotFound", missing)
		}
		return errors.Join(err, tx.DeleteTrack(track.ID))
	})
	inTx(t, s, func(tx *Tx) error {
		if _, err := tx.Source("a"); !errors.Is(err, ErrNotFound) {
			t.Errorf("source of a deleted track: error = %v, want ErrNotFound", err)
		}
		return nil
	})
}

func TestEntriesKeepRepeatedVideos(t *testing.T) {
	s := open(t)
	want := []library.Entry{
		{PlaylistID: "P", VideoID: "a", Position: 0},
		{PlaylistID: "P", VideoID: "b", Position: 1},
		{PlaylistID: "P", VideoID: "a", Position: 2},
	}
	inTx(t, s, func(tx *Tx) error {
		return errors.Join(tx.SavePlaylist(library.Playlist{ID: "P", Name: "Weeb", State: library.PlaylistTracked}),
			tx.ReplaceEntries("P", []string{"x"}), tx.ReplaceEntries("P", []string{"a", "b", "a"}))
	})
	inTx(t, s, func(tx *Tx) error {
		got, err := tx.Entries("P")
		if !reflect.DeepEqual(got, want) {
			t.Errorf("entries = %+v, want %+v", got, want)
		}
		return err
	})
}

func TestFailedTransactionChangesNothing(t *testing.T) {
	s := open(t)
	boom := errors.New("boom")
	err := s.InTx(t.Context(), func(tx *Tx) error {
		track := sample("Library/A/T.opus")
		return errors.Join(tx.SaveTrack(&track), boom)
	})
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want boom", err)
	}
	inTx(t, s, func(tx *Tx) error {
		tracks, err := tx.Tracks()
		if len(tracks) != 0 {
			t.Errorf("tracks = %+v, want none", tracks)
		}
		return err
	})
}

func TestPairsHaveNoOrder(t *testing.T) {
	s := open(t)
	a, b := sample("Library/A/A.opus"), sample("Library/A/B.opus")
	inTx(t, s, func(tx *Tx) error {
		return errors.Join(tx.SaveTrack(&a), tx.SaveTrack(&b),
			tx.SavePair(library.Pair{A: "b", B: "a", Score: 0.9, Verdict: library.PairUncertain}),
			tx.SavePair(library.Pair{A: "a", B: "b", Score: 0.9, Verdict: library.PairDifferent}))
	})
	inTx(t, s, func(tx *Tx) error {
		pairs, err := tx.Pairs()
		if want := []library.Pair{{A: "a", B: "b", Score: 0.9, Verdict: library.PairDifferent}}; !reflect.DeepEqual(pairs, want) {
			t.Errorf("pairs = %+v, want %+v", pairs, want)
		}
		return err
	})
}

func TestGenresDescriptionsAndMixes(t *testing.T) {
	s := open(t)
	track := sample("Library/A/T.opus")
	genres := []library.Genre{{Name: "Riddim", Family: "Dubstep", Styles: []string{"riddim", "tearout"}}, {Name: "Ambient"}}
	inTx(t, s, func(tx *Tx) error { return tx.SaveTrack(&track) })
	described := library.Description{Track: track.ID, Styles: []string{"tearout", "riddim"}, Mood: "dark", Energy: 4, Vocals: "none", GoodFor: []string{"gaming"}, Confidence: 0.5, Model: "m"}
	inTx(t, s, func(tx *Tx) error {
		return errors.Join(tx.SaveDescription(library.Description{Track: track.ID, Styles: []string{"old"}}),
			tx.SaveDescription(described), tx.SaveProposal("q1", genres[:1]), tx.SaveProposal("q2", genres),
			tx.ReplaceGenres([]library.Genre{{Name: "Old"}}), tx.ReplaceGenres(genres),
			tx.SaveMix("Night", []library.TrackID{track.ID}))
	})
	inTx(t, s, func(tx *Tx) error {
		gotGenres, err1 := tx.Genres()
		descriptions, err2 := tx.Descriptions()
		mixes, err3 := tx.Mixes()
		if !reflect.DeepEqual(gotGenres, genres) {
			t.Errorf("genres = %+v, want %+v", gotGenres, genres)
		}
		if want := map[library.TrackID]library.Description{track.ID: described}; !reflect.DeepEqual(descriptions, want) {
			t.Errorf("descriptions = %v, want %v", descriptions, want)
		}
		proposed, err4 := tx.Proposal("q2")
		if !reflect.DeepEqual(proposed, genres) {
			t.Errorf("proposal = %+v, want %+v", proposed, genres)
		}
		if _, err := tx.Proposal("q1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("an earlier proposal is still there: %v", err)
		}
		if want := []Mix{{Name: "Night", Tracks: []library.TrackID{track.ID}}}; !reflect.DeepEqual(mixes, want) {
			t.Errorf("mixes = %+v, want %+v", mixes, want)
		}
		return errors.Join(err1, err2, err3, err4)
	})
}

func TestProblemsAndLastSync(t *testing.T) {
	s := open(t)
	at := time.UnixMilli(1_790_000_000_000).UTC()
	inTx(t, s, func(tx *Tx) error {
		if got, err := tx.LastSync(); err != nil || !got.IsZero() {
			t.Errorf("last sync before any sync = %v, %v", got, err)
		}
		return errors.Join(tx.SetLastSync(at),
			tx.ReplaceProblems([]Problem{{Kind: "missing", Detail: "old"}, {Kind: "disk"}}),
			tx.MarkNotified("missing"),
			// A problem that is still there keeps its mark; one that is solved loses it.
			tx.ReplaceProblems([]Problem{{Kind: "missing", Detail: "new"}}))
	})
	inTx(t, s, func(tx *Tx) error {
		got, err := tx.Problems()
		if want := []Problem{{Kind: "missing", Detail: "new", Notified: true}}; !reflect.DeepEqual(got, want) {
			t.Errorf("problems = %+v, want %+v", got, want)
		}
		last, err2 := tx.LastSync()
		if !last.Equal(at) {
			t.Errorf("last sync = %v, want %v", last, at)
		}
		return errors.Join(err, err2)
	})
}

func TestOpenTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m3owsic.db")
	first, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	second, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer func() { _ = second.Close() }()
	track := sample("Library/A/T.opus")
	inTx(t, first, func(tx *Tx) error { return tx.SaveTrack(&track) })
	inTx(t, second, func(tx *Tx) error {
		_, err := tx.Track(track.ID)
		return err
	})
}

func TestLeftoversAndAttempts(t *testing.T) {
	s := open(t)
	early, late := time.UnixMilli(1000), time.UnixMilli(2000)
	inTx(t, s, func(tx *Tx) error {
		return errors.Join(
			tx.SaveLeftover(Leftover{Path: "a", Size: 1}), tx.SaveLeftover(Leftover{Path: "b", Size: 2}),
			tx.SaveLeftover(Leftover{Path: "a", Size: 3, Track: &library.Track{ID: 7, Genres: []string{"Riddim"}}}),
			tx.SaveLeftover(Leftover{Path: "c", Size: 4}),
			tx.DeleteLeftover("b"),
			tx.AddAttempt("x", "Song", early), tx.AddAttempt("y", "", early), tx.AddAttempt("x", "", late), tx.AddAttempt("z", "", late),
			tx.DeleteAttempts("z"),
		)
	})
	inTx(t, s, func(tx *Tx) error {
		left, errA := tx.Leftovers()
		if want := []Leftover{{"a", 3, &library.Track{ID: 7, Genres: []string{"Riddim"}}}, {"c", 4, nil}}; !reflect.DeepEqual(left, want) {
			t.Errorf("leftovers = %+v, want %+v", left, want)
		}
		tries, errB := tx.Attempts()
		if len(tries) != 2 || tries[0].VideoID != "y" || tries[1].Times != 2 || tries[1].Title != "Song" || !tries[1].Last.Equal(late) {
			t.Errorf("attempts = %+v", tries)
		}
		return errors.Join(errA, errB)
	})
}

func TestCallsAtOnceDoNotShareErrors(t *testing.T) {
	s := open(t)
	wrong := errors.New("wrong")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	results := make([]error, 60)
	var group sync.WaitGroup
	for i := range results {
		group.Go(func() {
			ctx := t.Context()
			if i%3 == 2 {
				ctx = cancelled
			}
			results[i] = s.InTx(ctx, func(tx *Tx) error {
				track := sample(fmt.Sprintf("Library/A/%d.opus", i))
				if err := tx.SaveTrack(&track); err != nil || i%3 == 0 {
					return err
				}
				return wrong
			})
		})
	}
	group.Wait()
	for i, err := range results {
		if want := []error{nil, wrong, context.Canceled}[i%3]; !errors.Is(err, want) || want == nil && err != nil {
			t.Errorf("call %d: %v, want %v", i, err, want)
		}
	}
	inTx(t, s, func(tx *Tx) error {
		tracks, err := tx.Tracks()
		if len(tracks) != 20 {
			t.Errorf("%d tracks were saved, want 20", len(tracks))
		}
		return err
	})
}
