// internal/ask/models_test.go

package ask

import "testing"

// A list of genres for 1796 songs was measured: 0.02 USD with Sonnet, 0.21 USD with Fable.
func TestSweepPriceHoldsTheList(t *testing.T) {
	for _, c := range []struct {
		model       string
		songs, all  int
		least, most float64
	}{
		{"claude-sonnet-5-5", 0, 1796, 0.02, 0.07},
		{"claude-fable-5-2", 0, 1796, 0.21, 0.30},
		{"claude-sonnet-5-5", 66, 66, 0.055, 0.07},
	} {
		if got, known := SweepPrice(c.model, c.songs, c.all); !known || got < c.least || got > c.most {
			t.Errorf("%s, %d of %d songs: %.3f", c.model, c.songs, c.all, got)
		}
	}
	if _, known := SweepPrice("gpt", 1, 1); known {
		t.Error("the price of an unknown model is known")
	}
}
