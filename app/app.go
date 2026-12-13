package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"baselinemgr/internal/repo"
	"baselinemgr/internal/settings"
	"baselinemgr/internal/x32"
)

// App is bound to the frontend: every exported method is callable from JS
// as window.go.main.App.<Method>.
type App struct {
	ctx context.Context

	mu      sync.Mutex
	st      *settings.Settings
	repo    *repo.Repo
	repoErr string
	cache   map[string][]FileDiff        // backup hash -> what changed in it
	changes map[string][]repo.FileChange // prefetched file lists for backups not yet in cache
}

func NewApp() *App {
	return &App{st: settings.Load(), cache: map[string][]FileDiff{}, changes: map[string][]repo.FileChange{}}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.openRepo()
}

func (a *App) openRepo() {
	exe, _ := os.Executable()
	cwd, _ := os.Getwd()
	starts := []string{a.st.RepoPath, cwd, filepath.Dir(exe)}
	if env := os.Getenv("BASELINE_REPO"); env != "" {
		starts = append([]string{env}, starts...)
	}
	r, err := repo.Find(starts...)
	if err != nil {
		a.repo, a.repoErr = nil, "Couldn't find the baseline folder. Use Settings → Choose folder."
		return
	}
	a.repo, a.repoErr = r, ""
	if a.st.RepoPath != r.Dir {
		a.st.RepoPath = r.Dir
		a.st.Save()
	}
}

func (a *App) needRepo() (*repo.Repo, error) {
	if a.repo == nil {
		return nil, errors.New(a.repoErr)
	}
	return a.repo, nil
}

// ---------- status ----------

type StatusInfo struct {
	RepoPath   string         `json:"repoPath"`
	RepoError  string         `json:"repoError"`
	Account    string         `json:"account"`
	Sync       repo.SyncState `json:"sync"`
	Unsaved    int            `json:"unsaved"`
	People     []string       `json:"people"`
	LastPerson string         `json:"lastPerson"`
	ConsoleIP  string         `json:"consoleIP"`
}

// Status is cheap: no network access.
func (a *App) Status() StatusInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := StatusInfo{RepoError: a.repoErr, People: a.st.People, LastPerson: a.st.LastPerson, ConsoleIP: a.st.ConsoleIP}
	if s.People == nil {
		s.People = []string{}
	}
	if a.repo == nil {
		return s
	}
	s.RepoPath = a.repo.Dir
	name, email := a.repo.Identity()
	s.Account = strings.TrimSpace(name + " <" + email + ">")
	s.Sync = a.repo.Sync()
	if ch, err := a.repo.WorkingChanges(); err == nil {
		s.Unsaved = len(ch)
	}
	return s
}

// CheckGitHub fetches from GitHub and reports how far apart we are.
func (a *App) CheckGitHub() (repo.SyncState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.needRepo()
	if err != nil {
		return repo.SyncState{}, err
	}
	if err := r.Fetch(); err != nil {
		s := r.Sync()
		s.Error = friendlyNetErr(err)
		return s, nil
	}
	s := r.Sync()
	s.Fetched = true
	return s, nil
}

func friendlyNetErr(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "Could not resolve host"), strings.Contains(msg, "unable to access"):
		return "Can't reach GitHub. Check the internet connection."
	case strings.Contains(msg, "Authentication failed"), strings.Contains(msg, "terminal prompts disabled"), strings.Contains(msg, "Permission denied"):
		return "GitHub refused the login for this computer's account. Ask whoever set up the workstation."
	}
	return msg
}

// ---------- diffs ----------

// FileDiff is what changed in one file, described for a sound engineer.
type FileDiff struct {
	Path    string      `json:"path"`
	OldPath string      `json:"oldPath,omitempty"`
	Status  string      `json:"status"`
	Kind    string      `json:"kind"` // "baseline" or "preset"
	Title   string      `json:"title"`
	Groups  []x32.Group `json:"groups"`
	Count   int         `json:"count"`
}

func kindOf(path string) string {
	if path == repo.BaselinePath {
		return "baseline"
	}
	if strings.HasSuffix(strings.ToLower(path), ".chn") {
		return "preset"
	}
	return "other"
}

func presetName(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

type textSource func(path string) (string, bool)

func (a *App) describe(files []repo.FileChange, oldSrc, newSrc textSource) []FileDiff {
	var names *x32.Doc
	if t, ok := newSrc(repo.BaselinePath); ok {
		names = x32.Parse(t)
	} else if t, ok := oldSrc(repo.BaselinePath); ok {
		names = x32.Parse(t)
	}
	var out []FileDiff
	for _, f := range files {
		oldPath := f.Path
		if f.OldPath != "" {
			oldPath = f.OldPath
		}
		ot, oldOK := oldSrc(oldPath)
		nt, newOK := newSrc(f.Path)
		fd := FileDiff{Path: f.Path, OldPath: f.OldPath, Status: f.Status, Kind: kindOf(f.Path)}
		switch fd.Kind {
		case "baseline":
			fd.Title = "Baseline scene"
			var o, n *x32.Doc
			if oldOK {
				o = x32.Parse(ot)
			}
			if newOK {
				n = x32.Parse(nt)
			}
			fd.Groups = x32.Compare(o, n, x32.Options{Names: names})
		case "preset":
			fd.Title = "Preset: " + presetName(f.Path)
			var o, n *x32.Doc
			if oldOK {
				o = x32.ParsePreset(ot)
			}
			if newOK {
				n = x32.ParsePreset(nt)
			}
			fd.Groups = x32.Compare(o, n, x32.Options{Preset: true, PresetName: presetName(f.Path), Names: names})
		default:
			fd.Title = f.Path
		}
		if fd.Groups == nil {
			fd.Groups = []x32.Group{}
		}
		for _, g := range fd.Groups {
			fd.Count += len(g.Changes)
		}
		out = append(out, fd)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Kind == "baseline") != (out[j].Kind == "baseline") {
			return out[i].Kind == "baseline"
		}
		return out[i].Path < out[j].Path
	})
	if out == nil {
		out = []FileDiff{}
	}
	return out
}

func (a *App) atRev(rev string) textSource {
	return func(p string) (string, bool) { return a.repo.Show(rev, p) }
}

func (a *App) working() textSource { return a.repo.ReadWorking }

// UnsavedChanges describes edits since the last backup.
func (a *App) UnsavedChanges() ([]FileDiff, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.needRepo()
	if err != nil {
		return nil, err
	}
	files, err := r.WorkingChanges()
	if err != nil {
		return nil, err
	}
	return a.describe(files, a.atRev("HEAD"), a.working()), nil
}

// prefetchChanges lists the files changed by every commit not yet in the
// cache with one git call, instead of one call per commit.
func (a *App) prefetchChanges(commits []repo.Commit) {
	var todo []repo.Commit
	for _, c := range commits {
		if _, ok := a.cache[c.Hash]; !ok {
			if _, ok := a.changes[c.Hash]; !ok {
				todo = append(todo, c)
			}
		}
	}
	got, err := a.repo.ChangesInCommits(todo)
	if err != nil {
		return // backupDiff falls back to asking per commit
	}
	for _, c := range todo {
		a.changes[c.Hash] = got[c.Hash] // nil: nothing in scope changed
	}
}

func (a *App) backupDiff(c repo.Commit) ([]FileDiff, error) {
	if d, ok := a.cache[c.Hash]; ok {
		return d, nil
	}
	files, ok := a.changes[c.Hash]
	if !ok {
		var err error
		if files, err = a.repo.CommitChanges(c.Parent, c.Hash); err != nil {
			return nil, err
		}
	}
	delete(a.changes, c.Hash)
	d := a.describe(files, a.atRev(c.Parent), a.atRev(c.Hash))
	a.cache[c.Hash] = d
	return d, nil
}

// BackupDiff describes what one backup changed compared with the one before.
func (a *App) BackupDiff(hash string) ([]FileDiff, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.needRepo()
	if err != nil {
		return nil, err
	}
	if d, ok := a.cache[hash]; ok {
		return d, nil
	}
	parent, _ := r.RevParse(hash + "^") // "" for the very first backup
	return a.backupDiff(repo.Commit{Hash: hash, Parent: parent})
}

// CompareToNow describes how the current files differ from a past backup
// (i.e. what restoring it would change).
func (a *App) CompareToNow(hash string) ([]FileDiff, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.needRepo()
	if err != nil {
		return nil, err
	}
	files, err := r.DiffToWorking(hash)
	if err != nil {
		return nil, err
	}
	return a.describe(files, a.atRev(hash), a.working()), nil
}

// ---------- history ----------

type HistoryEntry struct {
	repo.Commit
	Files      []string    `json:"files"`
	Highlights []string    `json:"highlights"`
	Groups     []x32.Group `json:"groups,omitempty"` // when filtered to one strip
	Touched    []Touch     `json:"touched"`          // every strip/preset it changed
}

// Touch is one strip (or preset) a backup changed, with a short summary
// per setting area, so the UI can filter by strip and by setting.
type Touch struct {
	Key    string `json:"key"`    // "strip:ch/03" or "file:presets/Vox.chn"
	Kind   string `json:"kind"`   // "Ch", "Bus", "Preset", ...
	Number string `json:"number"` // "3", "9–10", ""
	Name   string `json:"name"`
	Color  string `json:"color"`
	Order  int    `json:"order"`
	Parts  []Part `json:"parts"`
}

// Part is one item of a summary, e.g. {"Fader & mute", "fader +3.5 dB"}.
type Part struct {
	Section string `json:"section"`
	Text    string `json:"text"`
}

func touches(diff []FileDiff) []Touch {
	out := []Touch{} // never null in JSON
	byKey := map[string]int{}
	for _, fd := range diff {
		for _, g := range fd.Groups {
			t := Touch{Key: "strip:" + g.ID, Kind: g.Kind, Number: g.Number, Name: g.Name, Color: g.Color, Order: g.SortKey()}
			if fd.Kind != "baseline" {
				// A preset is one thing to the user, however it's grouped.
				t = Touch{Key: "file:" + fd.Path, Kind: "Preset", Name: fd.Title, Color: g.Color, Order: 1e9} // after strips, then by name
				if fd.Kind == "preset" {
					t.Name = presetName(fd.Path)
				}
			}
			i, ok := byKey[t.Key]
			if !ok {
				i = len(out)
				byKey[t.Key] = i
				out = append(out, t)
			}
			out[i].Parts = mergeParts(out[i].Parts, highlightParts(g))
		}
	}
	return out
}

func mergeParts(a, b []Part) []Part {
	for _, p := range b {
		if !slices.Contains(a, p) {
			a = append(a, p)
		}
	}
	return a
}

func (a *App) presetPaths() []string {
	matches, _ := filepath.Glob(filepath.Join(a.repo.Dir, repo.PresetsDir, "*.chn"))
	var out []string
	for _, m := range matches {
		rel, _ := filepath.Rel(a.repo.Dir, m)
		out = append(out, filepath.ToSlash(rel))
	}
	sort.Strings(out)
	return out
}

// PresetList returns the preset file paths.
func (a *App) PresetList() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.repo == nil {
		return []string{}
	}
	p := a.presetPaths()
	if p == nil {
		p = []string{}
	}
	return p
}

// History lists backups, newest first. filter is "" (everything),
// "file:<path>" or "strip:<id>" (e.g. "strip:ch/03").
func (a *App) History(filter string, limit int) ([]HistoryEntry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.needRepo()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 300
	}
	var paths []string
	strip := ""
	switch {
	case strings.HasPrefix(filter, "file:"):
		paths = []string{strings.TrimPrefix(filter, "file:")}
	case strings.HasPrefix(filter, "strip:"):
		strip = strings.TrimPrefix(filter, "strip:")
		paths = []string{repo.BaselinePath}
	}
	commits, err := r.Log(limit, paths...)
	if err != nil {
		return nil, err
	}
	a.prefetchChanges(commits)
	out := []HistoryEntry{}
	for _, c := range commits {
		diff, err := a.backupDiff(c)
		if err != nil {
			return nil, err
		}
		e := HistoryEntry{Commit: c, Files: []string{}, Highlights: []string{}, Touched: touches(diff)}
		for _, fd := range diff {
			if len(paths) == 1 && strip == "" && fd.Path != paths[0] {
				continue
			}
			e.Files = append(e.Files, fd.Title)
			for _, g := range fd.Groups {
				if strip != "" {
					if fd.Kind == "baseline" && g.ID == strip {
						e.Groups = append(e.Groups, g)
						e.Highlights = append(e.Highlights, highlight(g, false))
					}
					continue
				}
				if len(e.Highlights) < 6 {
					e.Highlights = append(e.Highlights, highlight(g, fd.Kind == "preset"))
				} else if len(e.Highlights) == 6 {
					e.Highlights = append(e.Highlights, "…and more")
				}
			}
		}
		if strip != "" && len(e.Groups) == 0 {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// highlight is a one-line summary of a group, e.g.
// "Ch 3 Keys: fader +3.5 dB, EQ, Sends".
func highlight(g x32.Group, preset bool) string {
	title := strings.TrimSpace(g.Kind + " " + g.Number)
	if preset {
		title = "Preset"
	}
	if g.Name != "" {
		title += " " + g.Name
	}
	var parts []string
	for _, p := range highlightParts(g) {
		parts = append(parts, p.Text)
	}
	return title + ": " + strings.Join(parts, ", ")
}

// highlightParts summarizes a group's changes, one item per setting area
// (fader, mute and preamp gain get their own, with the amount).
func highlightParts(g x32.Group) []Part {
	var parts []Part
	seen := map[string]bool{}
	for _, c := range g.Changes {
		key, text := c.Section, c.Section
		if text != "EQ" {
			text = strings.ToLower(text)
		}
		switch {
		case c.Label == "Channel":
			key, text = "mute", "unmuted"
			if c.After == "MUTED" {
				text = "muted"
			}
		case c.Label == "Fader":
			key, text = "fader", "fader "+cmp.Or(c.Delta, c.After)
		case strings.HasPrefix(c.Label, "Preamp gain"):
			key, text = "gain", "gain "+cmp.Or(c.Delta, c.After)
		}
		if !seen[key] {
			seen[key] = true
			parts = append(parts, Part{Section: c.Section, Text: text})
		}
	}
	return parts
}

// ---------- backups ----------

type BackupResult struct {
	Hash        string `json:"hash"`
	Uploaded    bool   `json:"uploaded"`
	UploadError string `json:"uploadError,omitempty"`
	Conflict    bool   `json:"conflict"`
}

// SaveBackup saves all unsaved changes as a backup by person, then uploads
// it to GitHub.
func (a *App) SaveBackup(person, note string) (BackupResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.needRepo()
	if err != nil {
		return BackupResult{}, err
	}
	hash, err := r.Backup(person, note, time.Now())
	if err != nil {
		return BackupResult{}, err
	}
	a.st.RememberPerson(person)
	a.st.Save()
	res := BackupResult{Hash: hash}
	if err := r.Push(); err != nil {
		res.Conflict = errors.Is(err, repo.ErrConflict)
		res.UploadError = uploadMessage(err)
	} else {
		res.Uploaded = true
	}
	return res, nil
}

func uploadMessage(err error) string {
	if errors.Is(err, repo.ErrConflict) {
		return "Someone else uploaded a backup from another computer that changes the same settings, so this one couldn't be merged automatically. It is saved on this computer. Ask for help to combine them."
	}
	return friendlyNetErr(err)
}

// Upload sends backups saved on this computer to GitHub.
func (a *App) Upload() (BackupResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.needRepo()
	if err != nil {
		return BackupResult{}, err
	}
	if err := r.Push(); err != nil {
		return BackupResult{Conflict: errors.Is(err, repo.ErrConflict), UploadError: uploadMessage(err)}, nil
	}
	return BackupResult{Uploaded: true}, nil
}

// GetLatest downloads backups made on other computers.
func (a *App) GetLatest() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.needRepo()
	if err != nil {
		return err
	}
	if ch, _ := r.WorkingChanges(); len(ch) > 0 {
		return errors.New("you have unsaved changes. Save a backup first (it will be combined with the newer ones), or undo them")
	}
	if err := r.Pull(); err != nil {
		return errors.New(uploadMessage(err))
	}
	return nil
}

// RestoreVersion copies files from a past backup into place. They then show
// up as unsaved changes to review and save. paths may be empty for
// "everything" (the baseline and all presets).
func (a *App) RestoreVersion(hash string, paths []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.needRepo()
	if err != nil {
		return err
	}
	return r.Restore(hash, paths...)
}

// DiscardChanges throws away unsaved changes (all, or just paths).
func (a *App) DiscardChanges(paths []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.needRepo()
	if err != nil {
		return err
	}
	return r.Discard(paths...)
}

// ---------- USB import / export ----------

type ImportItem struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Exists bool   `json:"exists"`
}

// PickImport lets the user choose .scn / .chn files (e.g. from a USB stick
// saved on the console) and says where each would go.
func (a *App) PickImport() ([]ImportItem, error) {
	r, err := a.needRepo()
	if err != nil {
		return nil, err
	}
	files, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Choose a scene (.scn) or channel presets (.chn) from the console's USB stick",
		Filters: []runtime.FileFilter{{DisplayName: "X32 scenes and presets (*.scn, *.chn)", Pattern: "*.scn;*.chn"}},
	})
	if err != nil {
		return nil, err
	}
	out := []ImportItem{}
	for _, f := range files {
		var target string
		switch strings.ToLower(filepath.Ext(f)) {
		case ".scn":
			target = repo.BaselinePath
		case ".chn":
			target = repo.PresetsDir + "/" + filepath.Base(f)
		default:
			continue
		}
		_, statErr := os.Stat(filepath.Join(r.Dir, target))
		out = append(out, ImportItem{Source: f, Target: target, Exists: statErr == nil})
	}
	return out, nil
}

// ApplyImport copies the chosen files into place.
func (a *App) ApplyImport(items []ImportItem) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.needRepo()
	if err != nil {
		return err
	}
	scenes := 0
	for _, it := range items {
		if it.Target == repo.BaselinePath {
			scenes++
		}
	}
	if scenes > 1 {
		return errors.New("choose only one scene file to become the baseline")
	}
	for _, it := range items {
		if it.Target != repo.BaselinePath && !(strings.HasPrefix(it.Target, repo.PresetsDir+"/") && !strings.Contains(strings.TrimPrefix(it.Target, repo.PresetsDir+"/"), "/")) {
			return fmt.Errorf("refusing to write %s", it.Target)
		}
		b, err := os.ReadFile(it.Source)
		if err != nil {
			return err
		}
		if len(x32.Parse(string(b)).Lines) == 0 && len(x32.ParsePreset(string(b)).Lines) == 0 {
			return fmt.Errorf("%s doesn't look like an X32 file", filepath.Base(it.Source))
		}
		if err := os.WriteFile(filepath.Join(r.Dir, it.Target), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ExportToFolder copies the baseline and presets to a folder (e.g. a USB
// stick to load on the console). Returns a message.
func (a *App) ExportToFolder() (string, error) {
	r, err := a.needRepo()
	if err != nil {
		return "", err
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Choose the USB stick (or a folder on it)"})
	if err != nil || dir == "" {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	files := append([]string{repo.BaselinePath}, a.presetPaths()...)
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(r.Dir, f))
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), b, 0o644); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("Copied the baseline and %d presets to %s", len(files)-1, dir), nil
}

// ---------- settings ----------

// ChooseRepo lets the user point the app at the baseline folder.
func (a *App) ChooseRepo() (StatusInfo, error) {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Choose the x32-baseline folder"})
	if err != nil || dir == "" {
		return a.Status(), err
	}
	r, err := repo.Open(dir)
	if err != nil {
		return a.Status(), err
	}
	a.mu.Lock()
	if a.repo != nil {
		a.repo.Close()
	}
	a.repo, a.repoErr = r, ""
	a.cache = map[string][]FileDiff{}
	a.changes = map[string][]repo.FileChange{}
	a.st.RepoPath = r.Dir
	a.st.Save()
	a.mu.Unlock()
	return a.Status(), nil
}

func (a *App) ForgetPerson(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.st.ForgetPerson(name)
	a.st.Save()
}

func (a *App) SetConsoleIP(ip string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.st.ConsoleIP = strings.TrimSpace(ip)
	return a.st.Save()
}
