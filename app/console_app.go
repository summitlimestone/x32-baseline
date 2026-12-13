package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"baselinemgr/internal/console"
	"baselinemgr/internal/repo"
	"baselinemgr/internal/x32"
)

// Console features: EXPERIMENTAL, tested only against a simulated X32.

func (a *App) dialConsole() (*console.Console, error) {
	a.mu.Lock()
	ip := a.st.ConsoleIP
	a.mu.Unlock()
	if ip == "" {
		return nil, errors.New("set the console's IP address first")
	}
	return console.Dial(ip)
}

func (a *App) progress(label string) console.Progress {
	return func(done, total int) {
		if done%25 == 0 || done == total {
			runtime.EventsEmit(a.ctx, "progress", map[string]any{"label": label, "done": done, "total": total})
		}
	}
}

// ConsoleInfo checks the connection.
func (a *App) ConsoleInfo() (console.Info, error) {
	c, err := a.dialConsole()
	if err != nil {
		return console.Info{}, err
	}
	defer c.Close()
	return c.Info()
}

func (a *App) consolePrep() (*console.Console, *repo.Repo, error) {
	r, err := a.needRepo()
	if err != nil {
		return nil, nil, err
	}
	c, err := a.dialConsole()
	if err != nil {
		return nil, nil, err
	}
	if _, err := c.Info(); err != nil {
		c.Close()
		return nil, nil, err
	}
	return c, r, nil
}

// ConsoleCaptureBaseline reads the console's current settings into the
// baseline file. The result shows up as unsaved changes for review.
func (a *App) ConsoleCaptureBaseline() error {
	c, r, err := a.consolePrep()
	if err != nil {
		return err
	}
	defer c.Close()
	text, ok := r.ReadWorking(repo.BaselinePath)
	if !ok {
		return errors.New("no baseline file to use as a template")
	}
	out, err := c.Capture(x32.Parse(text), 0, a.progress("Reading from console"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.Dir, repo.BaselinePath), []byte(out), 0o644)
}

// ConsoleLoadBaseline sends the baseline (as currently on disk) to the
// console and returns any settings that did not read back the same.
func (a *App) ConsoleLoadBaseline() ([]console.Mismatch, error) {
	c, r, err := a.consolePrep()
	if err != nil {
		return nil, err
	}
	defer c.Close()
	text, ok := r.ReadWorking(repo.BaselinePath)
	if !ok {
		return nil, errors.New("no baseline file")
	}
	bad, err := c.Load(x32.Parse(text), 0, a.progress("Sending to console"))
	if bad == nil {
		bad = []console.Mismatch{}
	}
	return bad, err
}

// defaultPresetTemplate is used when capturing a brand-new preset.
const defaultPresetTemplate = `/config
/preamp
/delay
/gate
/gate/filter
/dyn
/dyn/filter
/eq
/eq/1
/eq/2
/eq/3
/eq/4
/headamp/000
`

func checkPresetName(name string) (string, error) {
	name = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), ".chn"))
	if name == "" || strings.ContainsAny(name, `/\:*?"<>|`) || strings.HasPrefix(name, ".") {
		return "", errors.New("give the preset a simple name (no slashes or special characters)")
	}
	return repo.PresetsDir + "/" + name + ".chn", nil
}

// ConsoleCapturePreset reads channel ch (1-32) into a preset file. name is
// the preset's name (existing or new).
func (a *App) ConsoleCapturePreset(name string, ch int) error {
	if ch < 1 || ch > 32 {
		return errors.New("channel must be 1-32")
	}
	path, err := checkPresetName(name)
	if err != nil {
		return err
	}
	c, r, err := a.consolePrep()
	if err != nil {
		return err
	}
	defer c.Close()
	tmpl, ok := r.ReadWorking(path)
	if !ok {
		tmpl = defaultPresetTemplate
	}
	out, err := c.Capture(x32.ParsePreset(tmpl), ch, a.progress("Reading channel"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.Dir, path), []byte(out), 0o644)
}

// ConsoleLoadPreset sends a preset to channel ch (1-32).
func (a *App) ConsoleLoadPreset(path string, ch int) ([]console.Mismatch, error) {
	if ch < 1 || ch > 32 {
		return nil, errors.New("channel must be 1-32")
	}
	c, r, err := a.consolePrep()
	if err != nil {
		return nil, err
	}
	defer c.Close()
	text, ok := r.ReadWorking(path)
	if !ok {
		return nil, fmt.Errorf("can't read %s", path)
	}
	bad, err := c.Load(x32.ParsePreset(text), ch, a.progress("Sending preset"))
	if bad == nil {
		bad = []console.Mismatch{}
	}
	return bad, err
}
