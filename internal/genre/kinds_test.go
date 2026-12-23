// internal/genre/kinds_test.go

package genre

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/smegg99/m3owsic/internal/ask"
	"github.com/smegg99/m3owsic/internal/library"
)

func TestFindKinds(t *testing.T) {
	long := songs(3)
	for i, minutes := range []int{8, 60, 9} {
		long[i].Minutes = minutes
	}
	var prompt string
	f := &fakeClaude{reply: func(r ask.Request) (any, error) {
		prompt = r.Prompt
		return object{"recordings": []object{{"n": 1, "kind": "song"}, {"n": 2, "kind": "mix"}, {"n": 3, "kind": "sound"}, {"n": 9, "kind": "song"}}}, nil
	}}
	got, err := FindKinds(t.Context(), f, long, nil)
	if err != nil || len(got) != 3 {
		t.Fatalf("kinds = %v, %v", got, err)
	}
	if got[long[0].ID] != library.Song || got[long[1].ID] != library.Set || got[long[2].ID] != library.Sound {
		t.Errorf("kinds = %v", got)
	}
	if !strings.Contains(prompt, `"minutes":60`) {
		t.Errorf("Claude does not learn the length:\n%s", prompt)
	}
}

// A recording without an answer would otherwise be paid for again at every sync.
func TestKindsWithoutAnAnswerUseTheLength(t *testing.T) {
	long := songs(2)
	long[0].Minutes, long[1].Minutes = 8, 60
	f := &fakeClaude{reply: func(ask.Request) (any, error) {
		return object{"recordings": []object{{"n": 1, "kind": "banana"}}}, nil
	}}
	got, err := FindKinds(t.Context(), f, long, nil)
	if err != nil || got[long[0].ID] != library.Song || got[long[1].ID] != library.Set {
		t.Errorf("kinds = %v, %v", got, err)
	}
}

// One question after another made a big library wait for minutes.
func TestQuestionsRunSideBySide(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var now, most atomic.Int64
		a := askerFunc(func(any) {
			most.Store(max(most.Load(), now.Add(1)))
			time.Sleep(time.Second)
			now.Add(-1)
		})
		var heard []int
		began := time.Now()
		if _, err := FixNames(t.Context(), a, songs(8*batchSize-1), func(done, total int) {
			if total != 8*batchSize-1 {
				t.Errorf("total = %d", total)
			}
			heard = append(heard, done)
		}); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took != 2*time.Second || most.Load() != atOnce {
			t.Errorf("8 questions took %v, %d at once", took, most.Load())
		}
		if len(heard) != 9 || heard[0] != 0 || heard[8] != 8*batchSize-1 || !slices.IsSorted(heard) {
			t.Errorf("progress = %v", heard)
		}
	})
}
