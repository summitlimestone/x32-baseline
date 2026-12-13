package repo

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func write(t *testing.T, dir, path, text string) {
	t.Helper()
	p := filepath.Join(dir, path)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setup makes a fake GitHub (bare repo) and a workstation clone of it.
func setup(t *testing.T) (remote, clone string) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	root := t.TempDir()
	remote = filepath.Join(root, "remote.git")
	seed := filepath.Join(root, "seed")
	run(t, root, "init", "-q", "--bare", "-b", "main", remote)
	run(t, root, "init", "-q", "-b", "main", seed)
	run(t, seed, "config", "user.name", "SCLC Audio")
	run(t, seed, "config", "user.email", "audio@example.org")
	write(t, seed, BaselinePath, "#4.0# \"BASELINE\"\n/ch/01/mix ON -5.0 ON +0 OFF -oo\n")
	write(t, seed, "presets/Vox.chn", "/eq ON\n")
	write(t, seed, "README.md", "hi\n")
	run(t, seed, "add", ".")
	run(t, seed, "commit", "-qm", "first")
	run(t, seed, "remote", "add", "origin", remote)
	run(t, seed, "push", "-q", "origin", "main")

	clone = filepath.Join(root, "clone")
	run(t, root, "clone", "-q", remote, clone)
	run(t, clone, "config", "user.name", "SCLC Audio")
	run(t, clone, "config", "user.email", "audio@example.org")
	return remote, clone
}

func TestBackupRecordsPersonAndPushes(t *testing.T) {
	remote, clone := setup(t)
	r, err := Open(clone)
	if err != nil {
		t.Fatal(err)
	}
	write(t, clone, BaselinePath, "#4.0# \"BASELINE\"\n/ch/01/mix ON -9.0 ON +0 OFF -oo\n")
	write(t, clone, "presets/Keys.chn", "/eq OFF\n")
	write(t, clone, "README.md", "unrelated edit\n")

	ch, err := r.WorkingChanges()
	if err != nil || len(ch) != 2 {
		t.Fatalf("working changes = %+v, %v", ch, err)
	}

	when := time.Date(2026, 11, 29, 10, 30, 0, 0, time.Local)
	if _, err := r.Backup("Jamie", "Easter tweaks\nmore detail", when); err != nil {
		t.Fatal(err)
	}
	if err := r.Push(); err != nil {
		t.Fatal(err)
	}

	log := run(t, remote, "log", "-1", "--format=%an|%ae|%cn|%s|%b")
	want := "Jamie|audio@example.org|SCLC Audio|Backup 2026-11-29 10:30 — Easter tweaks|more detail\n\nSaved-by: Jamie"
	if strings.TrimSpace(log) != want {
		t.Fatalf("remote log = %q\nwant %q", log, want)
	}
	if !strings.Contains(run(t, clone, "status", "--porcelain"), "README.md") {
		t.Fatal("README edit should not have been committed")
	}

	commits, err := r.Log(10)
	if err != nil || len(commits) != 2 {
		t.Fatalf("log = %+v %v", commits, err)
	}
	c := commits[0]
	if c.Author != "Jamie" || c.Body != "more detail" || c.LocalOnly {
		t.Fatalf("commit = %+v", c)
	}
	files, _ := r.CommitChanges(c.Parent, c.Hash)
	if len(files) != 2 {
		t.Fatalf("files = %+v", files)
	}
	if _, err := r.Backup("Jamie", "", when); err == nil {
		t.Fatal("expected 'no changes' error")
	}
}

func TestPushMergesOtherWorkstation(t *testing.T) {
	remote, clone := setup(t)
	other := filepath.Join(filepath.Dir(clone), "other")
	run(t, filepath.Dir(clone), "clone", "-q", remote, other)
	run(t, other, "config", "user.name", "Other")
	run(t, other, "config", "user.email", "o@example.org")
	write(t, other, "presets/Vox.chn", "/eq OFF\n")
	run(t, other, "commit", "-qam", "other")
	run(t, other, "push", "-q")

	r, _ := Open(clone)
	write(t, clone, "presets/Bass.chn", "/eq ON\n")
	if _, err := r.Backup("Sam", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := r.Push(); err != nil {
		t.Fatalf("push should rebase over unrelated change: %v", err)
	}
	if s := r.Sync(); s.Ahead != 0 || s.Behind != 0 {
		t.Fatalf("sync = %+v", s)
	}

	// Now a real conflict: both edit the same line.
	run(t, other, "pull", "-q", "--rebase")
	write(t, other, "presets/Vox.chn", "/eq OFF\n/x 1\n")
	run(t, other, "commit", "-qam", "other2")
	run(t, other, "push", "-q")
	write(t, clone, "presets/Vox.chn", "/eq ON\n/x 2\n")
	r.Backup("Sam", "", time.Now())
	head := run(t, clone, "rev-parse", "HEAD")
	err := r.Push()
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
	if run(t, clone, "rev-parse", "HEAD") != head {
		t.Fatal("local backup should be kept untouched after a conflict")
	}
	if strings.TrimSpace(run(t, clone, "status", "--porcelain")) != "" {
		t.Fatal("working tree should be clean after conflict abort")
	}
}

func TestRestoreAndDiscard(t *testing.T) {
	_, clone := setup(t)
	r, _ := Open(clone)
	first := strings.TrimSpace(run(t, clone, "rev-parse", "HEAD"))

	write(t, clone, "presets/Keys.chn", "/eq OFF\n")
	write(t, clone, BaselinePath, "changed\n")
	r.Backup("Sam", "", time.Now())

	// Restoring the whole first version removes the later preset.
	if err := r.Restore(first); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(clone, "presets/Keys.chn")); !os.IsNotExist(err) {
		t.Fatal("Keys.chn should be gone after restoring first version")
	}
	text, _ := r.ReadWorking(BaselinePath)
	if !strings.Contains(text, "-5.0") {
		t.Fatalf("baseline not restored: %q", text)
	}
	if err := r.Discard(); err != nil {
		t.Fatal(err)
	}
	if ch, _ := r.WorkingChanges(); len(ch) != 0 {
		t.Fatalf("changes after discard: %+v", ch)
	}

	// Discarding a brand new, never-saved preset deletes it.
	write(t, clone, "presets/New.chn", "/eq ON\n")
	if err := r.Discard("presets/New.chn"); err != nil {
		t.Fatal(err)
	}
	if ch, _ := r.WorkingChanges(); len(ch) != 0 {
		t.Fatalf("changes after discard: %+v", ch)
	}

	// Restoring one file only touches that file.
	write(t, clone, "presets/Vox.chn", "/eq OFF\n")
	if err := r.Restore(first, BaselinePath); err != nil {
		t.Fatal(err)
	}
	ch, _ := r.WorkingChanges()
	if len(ch) != 2 {
		t.Fatalf("want baseline + Vox changed, got %+v", ch)
	}
}
