// internal/cli/doctor_test.go

package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smegg99/m3owsic/internal/app"
)

func doctor(t *testing.T) (code int, status map[string]string) {
	t.Helper()
	code, out, errOut := invoke(t, "doctor", "--json")
	var got doctorJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s%s", err, out, errOut)
	}
	if got.OK != (code == 0) {
		t.Errorf("ok = %v, exit %d", got.OK, code)
	}
	status = map[string]string{}
	for _, c := range got.Checks {
		status[c.Name] = c.Status
	}
	return code, status
}

func TestDoctor(t *testing.T) {
	isolate(t)
	fakeYouTube(t)
	fakeProgram(t, "yt-dlp", "echo 2026.12.01")
	if code, got := doctor(t); code != 1 || got["config"] != checkFailed || got["yt-dlp"] != checkOK {
		t.Errorf("without a config: exit %d, %v", code, got)
	}
	must(t, "init", "--library", "~/music", "--yes")
	code, got := doctor(t)
	if code != 0 || got["library"] != checkOK || got["claude"] != checkWarning || got["timer"] != checkWarning {
		t.Errorf("after init: exit %d, %v", code, got)
	}
	fakeProgram(t, "xdg-open", "")
	fakeProgram(t, "deno", "exit 1")
	if code, got := doctor(t); code != 0 || got["player"] != checkOK || got["deno"] != checkWarning {
		t.Errorf("without deno: exit %d, %v", code, got)
	}
	fakeProgram(t, "fpcalc", "exit 1")
	if code, got := doctor(t); code != 1 || got["fpcalc"] != checkFailed {
		t.Errorf("broken fpcalc: exit %d, %v", code, got)
	}
}

func TestDoctorChecksPremium(t *testing.T) {
	home := synced(t)
	if _, got := doctor(t); got["premium"] != "" {
		t.Errorf("without cookies: %v", got)
	}
	cookies := filepath.Join(home, "cookies.txt")
	if err := os.WriteFile(cookies, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(configOf(home))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configOf(home), append(body, "\npremium:\n  cookies: "+cookies+"\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, got := doctor(t); code != 1 || got["premium"] != checkFailed {
		t.Errorf("cookies without Premium: exit %d, %v", code, got)
	}
	dir, _, _ := strings.Cut(os.Getenv("PATH"), ":")
	program, err := os.ReadFile(filepath.Join(dir, "yt-dlp"))
	if err != nil {
		t.Fatal(err)
	}
	signal := "#!/bin/sh\necho '[debug] [youtube] Detected YouTube Premium subscription' >&2\n"
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), append([]byte(signal), program...), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, got := doctor(t); got["premium"] != checkOK {
		t.Errorf("cookies with Premium: %v", got)
	}
}

func TestDoctorMissesTheLibrary(t *testing.T) {
	home := synced(t)
	fakeAPI(t)
	fakeProgram(t, "yt-dlp", "echo 2026.12.01")
	if code, got := doctor(t); code != 0 || got["claude"] != checkOK {
		t.Errorf("exit %d, %v", code, got)
	}
	if err := os.Rename(filepath.Join(home, "music"), filepath.Join(home, "away")); err != nil {
		t.Fatal(err)
	}
	if code, got := doctor(t); code != 1 || got["library"] != checkFailed {
		t.Errorf("exit %d, %v", code, got)
	}
	if exists(filepath.Join(home, "music")) {
		t.Error("doctor created the library")
	}
}

func TestBackgroundSync(t *testing.T) {
	home := synced(t)
	log := filepath.Join(home, "notifications")
	fakeProgram(t, "notify-send", `echo "$@" >> '`+log+"'")
	path := filepath.Join(home, "XDG_CONFIG_HOME", "m3owsic", "config.yaml")
	a, err := app.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	release, err := a.Lock()
	if err != nil {
		t.Fatal(err)
	}
	must(t, "sync", "--background")
	release()

	must(t, "sync", "--background")
	if exists(log) {
		t.Error("a sync without news showed a notification")
	}
	// Without its data m3owsic downloads everything again.
	forget := func() {
		if err := errors.Join(os.RemoveAll(filepath.Join(home, "XDG_DATA_HOME")), os.RemoveAll(filepath.Join(home, "music"))); err != nil {
			t.Fatal(err)
		}
	}
	forget()
	must(t, "sync", "--background")
	body, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(body), "New songs: 2") || !strings.Contains(string(body), "Kanro - Insomnia") {
		t.Errorf("notifications, %v:\n%s", err, body)
	}
	forget()
	fakeProgram(t, "notify-send", "echo no desktop >&2; exit 1")
	if _, errOut := must(t, "sync", "--background"); !strings.Contains(errOut, "no desktop") {
		t.Errorf("the reason is not shown:\n%s", errOut)
	}
}

func TestServiceRefusesATemporaryProgram(t *testing.T) {
	home := synced(t)
	refused(t, 1, "just install", "service", "install")
	if exists(filepath.Join(home, "XDG_CONFIG_HOME", "systemd")) {
		t.Error("units were written")
	}
	must(t, "service", "uninstall")
}
