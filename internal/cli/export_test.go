// internal/cli/export_test.go

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smegg99/m3owsic/internal/audio"
)

func TestExport(t *testing.T) {
	home := synced(t)
	refused(t, 1, "no export target yet", "export", "car")
	drive := filepath.Join(home, "CAR")
	path := filepath.Join(home, "XDG_CONFIG_HOME", "m3owsic", "config.yaml")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body = append(body, "export:\n  car: {path: "+drive+", format: mp3, quality: 128k, include: [Weeb]}\n  bad: {path: "+drive+", include: [Wob]}\n"...)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	refused(t, 1, "Known: bad, car", "export", "bike")
	refused(t, 1, drive+" does not exist", "export", "car")
	if err := os.Mkdir(drive, 0o755); err != nil {
		t.Fatal(err)
	}
	refused(t, 1, "Known: Weeb", "export", "bad")

	song := filepath.Join(drive, "Weeb/001 - Kanro - Insomnia.mp3")
	plan := answer[exportJSON](t, "export", "car", "--dry-run")
	if plan.Done || len(plan.Copied) != 2 || exists(song) {
		t.Errorf("dry run = %+v, wrote = %v", plan, exists(song))
	}
	must(t, "export", "car")
	if tags, err := (audio.Tools{}).ReadTags(song); err != nil || tags.Title != "Insomnia" {
		t.Errorf("exported song = %+v, %v", tags, err)
	}
	if again := answer[exportJSON](t, "export", "car"); !again.Done || len(again.Copied) != 0 || again.Kept != 2 {
		t.Errorf("second export = %+v", again)
	}

	if err := os.WriteFile(filepath.Join(drive, ".m3owsic.json"), []byte(`{"files":{"../x":{"song":"","size":1}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := invoke(t, "export", "car", "--lang", "pl")
	if code != 1 || !strings.Contains(errOut, "jest uszkodzona") || !strings.Contains(errOut, "../x") {
		t.Errorf("hostile list: exit %d\n%s", code, errOut)
	}
}
