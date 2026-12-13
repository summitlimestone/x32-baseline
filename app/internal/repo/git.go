// Package repo wraps the git operations the app needs, limited to the
// baseline scene and the channel presets. It shells out to the system git
// so the workstation's existing credentials (credential helper, SSH keys)
// are used for pushing.
package repo

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	BaselinePath = "scenes/BASELINE.scn"
	PresetsDir   = "presets"
	Remote       = "origin"
	MainBranch   = "main"
	emptyTree    = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	SavedByKey   = "Saved-by"
)

// Scope is the set of paths the app manages.
var Scope = []string{BaselinePath, PresetsDir + "/"}

// Repo is a git working copy.
type Repo struct {
	Dir string

	batchMu sync.Mutex
	batch   *catFile // see batch.go
}

// Open checks that dir is a git repository containing the baseline.
func Open(dir string) (*Repo, error) {
	r := &Repo{Dir: dir}
	top, err := r.git("rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("%s is not a git repository", dir)
	}
	r.Dir = strings.TrimSpace(top)
	if _, err := os.Stat(filepath.Join(r.Dir, BaselinePath)); err != nil {
		return nil, fmt.Errorf("%s does not contain %s", r.Dir, BaselinePath)
	}
	return r, nil
}

// Find walks up from each start directory looking for the repository.
func Find(starts ...string) (*Repo, error) {
	for _, s := range starts {
		if s == "" {
			continue
		}
		dir, _ := filepath.Abs(s)
		for {
			if _, err := os.Stat(filepath.Join(dir, BaselinePath)); err == nil {
				if r, err := Open(dir); err == nil {
					return r, nil
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return nil, errors.New("could not find the baseline repository")
}

// GitError carries git's own message.
type GitError struct {
	Args   []string
	Stderr string
	Err    error
}

func (e *GitError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = e.Err.Error()
	}
	return "git " + strings.Join(e.Args, " ") + ": " + msg
}

func (r *Repo) git(args ...string) (string, error) {
	return r.gitEnv(nil, args...)
}

func (r *Repo) gitEnv(env []string, args ...string) (string, error) {
	return r.run(r.command(env, args...), args)
}

// command prepares a git command in the repository, with no console window
// on Windows and no password prompts.
func (r *Repo) command(env []string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", r.Dir}, args...)...)
	hideWindow(cmd)
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0", // never hang waiting for a password
		"GIT_ASKPASS=",
		"LC_ALL=C",
	)
	cmd.Env = append(cmd.Env, env...)
	return cmd
}

func (r *Repo) run(cmd *exec.Cmd, args []string) (string, error) {
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.String(), &GitError{Args: args, Stderr: errb.String(), Err: err}
	}
	return out.String(), nil
}

// Branch returns the current branch name.
func (r *Repo) Branch() string {
	out, err := r.git("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// Identity is the shared account's git identity.
func (r *Repo) Identity() (name, email string) {
	n, _ := r.git("config", "user.name")
	e, _ := r.git("config", "user.email")
	return strings.TrimSpace(n), strings.TrimSpace(e)
}

// FileChange is one changed file.
type FileChange struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"` // for renames
	Status  string `json:"status"`            // added, deleted, modified, renamed
}

// WorkingChanges lists files in scope that differ from the last commit,
// including new (untracked) files.
func (r *Repo) WorkingChanges() ([]FileChange, error) {
	args := append([]string{"status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames", "--"}, Scope...)
	out, err := r.git(args...)
	if err != nil {
		return nil, err
	}
	var res []FileChange
	for _, rec := range strings.Split(out, "\x00") {
		if len(rec) < 4 {
			continue
		}
		x, y, path := rec[0], rec[1], rec[3:]
		st := "modified"
		switch {
		case x == '?' || x == 'A':
			st = "added"
		case x == 'D' || y == 'D':
			st = "deleted"
		}
		res = append(res, FileChange{Path: path, Status: st})
	}
	return res, nil
}

// CommitChanges lists files in scope changed between two commits.
// from may be "" to mean "nothing" (the empty tree).
func (r *Repo) CommitChanges(from, to string) ([]FileChange, error) {
	if from == "" {
		from = emptyTree
	}
	args := append([]string{"diff", "--name-status", "-z", "-M", from, to, "--"}, Scope...)
	out, err := r.git(args...)
	if err != nil {
		return nil, err
	}
	return parseNameStatus(strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")), nil
}

// parseNameStatus parses the NUL-separated fields of --name-status -z output.
func parseNameStatus(f []string) []FileChange {
	var res []FileChange
	for i := 0; i < len(f); i++ {
		code := f[i]
		if code == "" {
			continue
		}
		switch code[0] {
		case 'R', 'C':
			if i+2 >= len(f) {
				return res
			}
			res = append(res, FileChange{OldPath: f[i+1], Path: f[i+2], Status: "renamed"})
			i += 2
		default:
			if i+1 >= len(f) {
				return res
			}
			st := map[byte]string{'A': "added", 'D': "deleted"}[code[0]]
			if st == "" {
				st = "modified"
			}
			res = append(res, FileChange{Path: f[i+1], Status: st})
			i++
		}
	}
	return res
}

// RevParse resolves a revision to a full hash.
func (r *Repo) RevParse(rev string) (string, error) {
	out, err := r.git("rev-parse", "--verify", "--quiet", rev+"^{commit}")
	return strings.TrimSpace(out), err
}

// DiffToWorking lists files in scope that differ between rev and the
// working tree, including new files not yet saved in any backup.
func (r *Repo) DiffToWorking(rev string) ([]FileChange, error) {
	args := append([]string{"diff", "--name-status", "-z", "--no-renames", rev, "--"}, Scope...)
	out, err := r.git(args...)
	if err != nil {
		return nil, err
	}
	var res []FileChange
	seen := map[string]bool{}
	f := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		st := map[byte]string{'A': "added", 'D': "deleted"}[f[i][0]]
		if st == "" {
			st = "modified"
		}
		res = append(res, FileChange{Path: f[i+1], Status: st})
		seen[f[i+1]] = true
	}
	// Untracked files are invisible to git diff.
	work, err := r.WorkingChanges()
	if err != nil {
		return nil, err
	}
	for _, w := range work {
		if w.Status != "added" || seen[w.Path] {
			continue
		}
		if _, existed := r.Show(rev, w.Path); existed {
			res = append(res, FileChange{Path: w.Path, Status: "modified"})
		} else {
			res = append(res, FileChange{Path: w.Path, Status: "added"})
		}
	}
	return res, nil
}

// Show returns a file's contents at a revision. ok is false when the file
// did not exist there.
func (r *Repo) Show(rev, path string) (string, bool) {
	if rev == "" {
		return "", false
	}
	if isHash(rev) {
		if out, found, err := r.showBatch(rev, path); err == nil {
			return out, found
		}
		// Fall back to a one-off git call if the batch reader failed.
	}
	out, err := r.git("show", rev+":"+path)
	if err != nil {
		return "", false
	}
	return out, true
}

// ReadWorking returns a file from the working tree.
func (r *Repo) ReadWorking(path string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(r.Dir, path))
	if err != nil {
		return "", false
	}
	return string(b), true
}

// Commit is one backup in the history.
type Commit struct {
	Hash      string    `json:"hash"`
	Short     string    `json:"short"`
	Parent    string    `json:"parent"`
	Author    string    `json:"author"`  // who saved it (Saved-by trailer, else git author)
	Account   string    `json:"account"` // the git author name
	When      time.Time `json:"when"`
	Subject   string    `json:"subject"`
	Body      string    `json:"body"`
	LocalOnly bool      `json:"localOnly"` // not yet uploaded
}

// Log lists commits that touched the scope (or just paths, if given),
// newest first.
func (r *Repo) Log(limit int, paths ...string) ([]Commit, error) {
	if len(paths) == 0 {
		paths = Scope
	}
	args := []string{"log", "--first-parent", "-z", "--format=%H%x1f%P%x1f%an%x1f%aI%x1f%s%x1f%b"}
	if limit > 0 {
		args = append(args, "-n", strconv.Itoa(limit))
	}
	args = append(args, "--")
	args = append(args, paths...)
	out, err := r.git(args...)
	if err != nil {
		if strings.Contains(err.Error(), "does not have any commits") {
			return nil, nil
		}
		return nil, err
	}
	unpushed := r.unpushedSet()
	var res []Commit
	for _, rec := range strings.Split(out, "\x00") {
		f := strings.Split(strings.TrimLeft(rec, "\n"), "\x1f")
		if len(f) < 6 {
			continue
		}
		when, _ := time.Parse(time.RFC3339, f[3])
		c := Commit{Hash: f[0], Short: f[0][:7], Author: f[2], Account: f[2], When: when, Subject: f[4], Body: strings.TrimSpace(f[5])}
		if parents := strings.Fields(f[1]); len(parents) > 0 {
			c.Parent = parents[0]
		}
		c.Body, c.Author = splitSavedBy(c.Body, c.Author)
		c.LocalOnly = unpushed[c.Hash]
		res = append(res, c)
	}
	return res, nil
}

func splitSavedBy(body, author string) (string, string) {
	var keep []string
	for _, l := range strings.Split(body, "\n") {
		if v, ok := strings.CutPrefix(l, SavedByKey+": "); ok {
			author = strings.TrimSpace(v)
			continue
		}
		keep = append(keep, l)
	}
	return strings.TrimSpace(strings.Join(keep, "\n")), author
}

func (r *Repo) unpushedSet() map[string]bool {
	set := map[string]bool{}
	out, err := r.git("rev-list", "HEAD", "--not", "--remotes="+Remote)
	if err != nil {
		return set
	}
	for _, h := range strings.Fields(out) {
		set[h] = true
	}
	return set
}

// Backup commits every change in scope as a backup made by person and
// returns the new commit hash. note is optional.
func (r *Repo) Backup(person, note string, now time.Time) (string, error) {
	person = strings.TrimSpace(person)
	if person == "" {
		return "", errors.New("please choose who is saving this backup")
	}
	// git add fails on a pathspec that matches nothing at all, e.g. a
	// presets folder that was never created.
	var addPaths []string
	for _, p := range Scope {
		if _, err := os.Stat(filepath.Join(r.Dir, p)); err == nil {
			addPaths = append(addPaths, p)
		} else if out, _ := r.git("ls-files", "--", p); strings.TrimSpace(out) != "" {
			addPaths = append(addPaths, p) // deleted, but tracked
		}
	}
	if len(addPaths) > 0 {
		if _, err := r.git(append([]string{"add", "-A", "--"}, addPaths...)...); err != nil {
			return "", err
		}
	}
	out, err := r.git(append([]string{"diff", "--cached", "--name-only", "-z", "--"}, Scope...)...)
	if err != nil {
		return "", err
	}
	staged := strings.FieldsFunc(out, func(r rune) bool { return r == 0 })
	if len(staged) == 0 {
		return "", errors.New("there are no changes to back up")
	}

	accName, email := r.Identity()
	var env []string
	if email == "" {
		email = "baseline-manager@localhost"
		env = append(env, "GIT_COMMITTER_EMAIL="+email)
	}
	if accName == "" {
		env = append(env, "GIT_COMMITTER_NAME=Baseline Manager")
	}
	subject := "Backup " + now.Format("2006-01-02 15:04")
	if n := strings.TrimSpace(note); n != "" {
		first, rest, _ := strings.Cut(n, "\n")
		subject += " — " + strings.TrimSpace(first)
		note = strings.TrimSpace(rest)
	} else {
		note = ""
	}
	args := []string{"commit", "--no-verify", "--author", fmt.Sprintf("%s <%s>", sanitize(person), email), "-m", subject}
	if note != "" {
		args = append(args, "-m", note)
	}
	// Commit exactly the staged backup files, so anything else that happens
	// to be staged in the repository is left alone.
	args = append(args, "-m", SavedByKey+": "+sanitize(person), "--")
	args = append(args, staged...)
	if _, err := r.gitEnv(env, args...); err != nil {
		return "", err
	}
	h, err := r.git("rev-parse", "HEAD")
	return strings.TrimSpace(h), err
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '<' || r == '>' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, s)
}

// SyncState describes how this copy relates to GitHub.
type SyncState struct {
	Branch  string `json:"branch"`
	Ahead   int    `json:"ahead"`  // backups not uploaded yet
	Behind  int    `json:"behind"` // backups on GitHub not downloaded yet
	Fetched bool   `json:"fetched"`
	Error   string `json:"error,omitempty"`
}

// Fetch updates knowledge of GitHub's copy.
func (r *Repo) Fetch() error {
	_, err := r.git("fetch", "--quiet", Remote)
	return err
}

// Sync reports ahead/behind counts against origin/main (without fetching).
func (r *Repo) Sync() SyncState {
	s := SyncState{Branch: r.Branch()}
	out, err := r.git("rev-list", "--left-right", "--count", "HEAD..."+Remote+"/"+MainBranch)
	if err != nil {
		s.Error = err.Error()
		return s
	}
	f := strings.Fields(out)
	if len(f) == 2 {
		s.Ahead, _ = strconv.Atoi(f[0])
		s.Behind, _ = strconv.Atoi(f[1])
	}
	return s
}

// ErrConflict means someone else changed the same settings elsewhere.
var ErrConflict = errors.New("conflict")

// Pull brings in backups from GitHub, keeping unsaved edits. On conflict it
// leaves the repository exactly as it was and returns ErrConflict.
func (r *Repo) Pull() error {
	if err := r.Fetch(); err != nil {
		return err
	}
	if s := r.Sync(); s.Behind == 0 {
		return nil
	}
	_, err := r.git("pull", "--rebase", "--autostash", "--no-edit", Remote, MainBranch)
	if err != nil {
		r.git("rebase", "--abort")
		// --autostash puts edits back on abort; make sure nothing is left stashed by us.
		return fmt.Errorf("%w: %v", ErrConflict, err)
	}
	return nil
}

// Push uploads local backups to GitHub's main branch, first pulling in
// anything newer.
func (r *Repo) Push() error {
	if b := r.Branch(); b != MainBranch {
		return fmt.Errorf("this copy is on branch %q, not %q; ask for help", b, MainBranch)
	}
	if _, err := r.git("push", Remote, MainBranch); err == nil {
		return nil
	}
	if err := r.Pull(); err != nil {
		return err
	}
	_, err := r.git("push", Remote, MainBranch)
	return err
}

// Restore puts files from a past revision into the working tree (so they
// show as unsaved changes). paths defaults to the whole scope. Files that
// did not exist at rev are removed.
func (r *Repo) Restore(rev string, paths ...string) error {
	if len(paths) == 0 {
		paths = Scope
	}
	var existing, missing []string
	for _, p := range paths {
		if strings.HasSuffix(p, "/") {
			existing = append(existing, p)
			continue
		}
		if _, ok := r.Show(rev, p); ok {
			existing = append(existing, p)
		} else {
			missing = append(missing, p)
		}
	}
	for _, p := range missing {
		if err := os.Remove(filepath.Join(r.Dir, p)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, p := range existing {
		if strings.HasSuffix(p, "/") {
			if _, ok := r.Show(rev, strings.TrimSuffix(p, "/")); !ok {
				continue // directory did not exist then
			}
			// Remove untracked files too, so the folder matches exactly.
			if _, err := r.git("clean", "-f", "-q", "--", p); err != nil {
				return err
			}
		}
		if _, err := r.git("restore", "--source="+rev, "--staged", "--worktree", "--", p); err != nil {
			return err
		}
	}
	return nil
}

// Discard throws away unsaved changes to paths (default: whole scope).
func (r *Repo) Discard(paths ...string) error {
	return r.Restore("HEAD", paths...)
}
