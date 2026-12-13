package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"baselinemgr/internal/repo"
	"baselinemgr/internal/settings"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

const scene = `#4.0# "BASELINE" "" %000000000 1
/ch/01/config "Kick" 1 RD 1
/ch/01/eq ON
/ch/01/eq/1 LShv 100.0 +0.00 2.0
/ch/01/mix ON  -5.0 ON +0 OFF   -oo
`

// TestBackupHistoryRollback walks through what a volunteer would do:
// change a fader, save a backup, look at history, roll back.
func TestBackupHistoryRollback(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	root := t.TempDir()
	remote, work := filepath.Join(root, "gh.git"), filepath.Join(root, "work")
	git(t, root, "init", "-q", "--bare", "-b", "main", remote)
	git(t, root, "init", "-q", "-b", "main", work)
	git(t, work, "config", "user.name", "SCLC Audio")
	git(t, work, "config", "user.email", "audio@example.org")
	os.MkdirAll(filepath.Join(work, "scenes"), 0o755)
	os.MkdirAll(filepath.Join(work, "presets"), 0o755)
	os.WriteFile(filepath.Join(work, repo.BaselinePath), []byte(scene), 0o644)
	git(t, work, "add", ".")
	git(t, work, "commit", "-qm", "start")
	git(t, work, "remote", "add", "origin", remote)
	git(t, work, "push", "-q", "-u", "origin", "main")

	r, err := repo.Open(work)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{st: &settings.Settings{}, repo: r, cache: map[string][]FileDiff{}, changes: map[string][]repo.FileChange{}}

	edit := strings.Replace(scene, "-5.0", "-2.0", 1)
	os.WriteFile(filepath.Join(work, repo.BaselinePath), []byte(edit), 0o644)

	diff, err := a.UnsavedChanges()
	if err != nil || len(diff) != 1 || diff[0].Count != 1 {
		t.Fatalf("unsaved = %+v, %v", diff, err)
	}
	g := diff[0].Groups[0]
	if g.Name != "Kick" || g.Changes[0].Label != "Fader" || g.Changes[0].Delta != "+3 dB" {
		t.Fatalf("group = %+v", g)
	}
	if s := a.Status(); s.Unsaved != 1 {
		t.Fatalf("status = %+v", s)
	}

	res, err := a.SaveBackup("Jamie", "Kick up a bit")
	if err != nil || !res.Uploaded {
		t.Fatalf("save = %+v, %v", res, err)
	}

	hist, err := a.History("", 0)
	if err != nil || len(hist) != 2 {
		t.Fatalf("history = %+v, %v", hist, err)
	}
	if hist[0].Author != "Jamie" || hist[0].Highlights[0] != "Ch 1 Kick: fader +3 dB" {
		t.Fatalf("entry = %+v", hist[0])
	}
	want := []Touch{{Key: "strip:ch/01", Kind: "Ch", Number: "1", Name: "Kick", Color: hist[0].Touched[0].Color, Order: hist[0].Touched[0].Order,
		Parts: []Part{{Section: "Fader & mute", Text: "fader +3 dB"}}}}
	if !reflect.DeepEqual(hist[0].Touched, want) {
		t.Fatalf("touched = %+v", hist[0].Touched)
	}
	strip, _ := a.History("strip:ch/01", 0)
	if len(strip) != 2 || len(strip[0].Groups) != 1 {
		t.Fatalf("strip history = %+v", strip)
	}

	// Roll back to the first backup: shows up as unsaved changes.
	if err := a.RestoreVersion(hist[1].Hash, nil); err != nil {
		t.Fatal(err)
	}
	diff, _ = a.UnsavedChanges()
	if len(diff) != 1 || diff[0].Groups[0].Changes[0].After != "−5.0 dB" {
		t.Fatalf("after rollback = %+v", diff)
	}
	now, _ := a.CompareToNow(hist[1].Hash)
	if len(now) != 0 {
		t.Fatalf("restored files should equal that backup, got %+v", now)
	}
	if err := a.DiscardChanges(nil); err != nil {
		t.Fatal(err)
	}
	if diff, _ = a.UnsavedChanges(); len(diff) != 0 {
		t.Fatalf("after discard = %+v", diff)
	}
}
