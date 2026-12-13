// Package settings stores the app's per-workstation settings (shared by
// everyone who uses the workstation account).
package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

type Settings struct {
	RepoPath   string   `json:"repoPath"`
	ConsoleIP  string   `json:"consoleIP"`
	People     []string `json:"people"`
	LastPerson string   `json:"lastPerson"`

	path string
}

// Load reads the settings file, returning defaults if there is none.
func Load() *Settings {
	s := &Settings{}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	s.path = filepath.Join(dir, "baseline-manager", "settings.json")
	if b, err := os.ReadFile(s.path); err == nil {
		json.Unmarshal(b, s)
	}
	return s
}

// Save writes the settings file.
func (s *Settings) Save() error {
	if s.path == "" {
		return nil // not loaded from disk (tests)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// RememberPerson adds a name to the list of people (case-insensitively
// de-duplicated) and makes it the default for next time.
func (s *Settings) RememberPerson(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	s.LastPerson = name
	if slices.ContainsFunc(s.People, func(p string) bool { return strings.EqualFold(p, name) }) {
		return
	}
	s.People = append(s.People, name)
	sort.Slice(s.People, func(i, j int) bool { return strings.ToLower(s.People[i]) < strings.ToLower(s.People[j]) })
}

// ForgetPerson removes a name from the list.
func (s *Settings) ForgetPerson(name string) {
	s.People = slices.DeleteFunc(s.People, func(p string) bool { return strings.EqualFold(p, name) })
	if strings.EqualFold(s.LastPerson, name) {
		s.LastPerson = ""
	}
}
