// internal/alert/alert_test.go

package alert

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/smegg99/m3owsic/internal/config"
	"github.com/smegg99/m3owsic/internal/library"
	"github.com/smegg99/m3owsic/internal/store"
)

type plain struct{}

func (plain) Problem(p store.Problem) string { return p.Kind + " " + p.Detail }
func (plain) NewSongs(n int) string          { return "new " + strconv.Itoa(n) }
func (plain) More(n int) string              { return "more " + strconv.Itoa(n) }

func TestReport(t *testing.T) {
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var sent []string
	var broken error
	a := Alerter{Config: config.Alerts{ActionNeeded: true, NewSongs: true}, Store: db, Words: plain{}}
	a.Send = func(_ context.Context, title, body string) error {
		if broken == nil {
			sent = append(sent, title+": "+body)
		}
		return broken
	}
	report := func(when string, songs int, want []string, problems ...store.Problem) {
		t.Helper()
		if err := db.InTx(t.Context(), func(tx *store.Tx) error { return tx.ReplaceProblems(problems) }); err != nil {
			t.Fatal(err)
		}
		added := make([]library.Track, songs)
		for i := range added {
			added[i] = library.Track{Artist: `A<b>\n`, Title: strconv.Itoa(i)}
		}
		sent = nil
		if err := a.Report(t.Context(), added); !errors.Is(err, broken) {
			t.Errorf("%s: %v", when, err)
		}
		if !reflect.DeepEqual(sent, want) {
			t.Errorf("%s: sent %q, want %q", when, sent, want)
		}
	}
	disk, review := store.Problem{Kind: "disk", Detail: "1 GB"}, store.Problem{Kind: "review", Detail: "2"}

	report("nothing", 0, nil)
	report("new songs", 5, []string{"new 5: A&lt;b&gt;\\\\n - 0\nA&lt;b&gt;\\\\n - 1\nA&lt;b&gt;\\\\n - 2\nmore 2"})
	report("a problem", 0, []string{"M3owsic: disk 1 GB"}, disk)
	report("the same problem", 0, nil, disk)
	report("a second problem", 0, []string{"M3owsic: review 2"}, disk, review)
	report("solved", 0, nil)
	broken = errors.New("no notify-send")
	report("no notify-send", 0, nil, disk)
	broken = nil
	report("the problem is back", 0, []string{"M3owsic: disk 1 GB"}, disk)
	report("solved again", 0, nil)
	a.Config.ActionNeeded = false
	report("problems off", 1, []string{"new 1: A&lt;b&gt;\\\\n - 0"}, disk)
	a.Config = config.Alerts{ActionNeeded: true}
	report("new songs off", 1, []string{"M3owsic: disk 1 GB"}, disk)
}
