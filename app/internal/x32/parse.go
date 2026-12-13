// Package x32 understands the text format the Behringer X32 uses for scene
// (.scn) and channel preset (.chn) files, and turns differences between two
// versions into descriptions a sound engineer would recognise.
package x32

import (
	"strings"
)

// Line is one "/path arg arg ..." line from a scene or preset file.
type Line struct {
	Path string   // e.g. "/ch/03/eq/2"
	Args []string // unquoted arguments
	Raw  string   // the original text of the line
}

// Doc is a parsed scene or preset file.
type Doc struct {
	Header string // "#4.0# ..." first line, if any
	Lines  []Line
	byPath map[string]int
}

// PresetPrefix is the strip prefix used internally for channel preset files,
// whose paths are relative ("/eq/1" rather than "/ch/03/eq/1").
const PresetPrefix = "/ch/00"

// Parse reads a scene file. Paths are kept as written.
func Parse(text string) *Doc { return parse(text, "") }

// ParsePreset reads a channel preset file. Relative channel paths are
// prefixed with PresetPrefix so they can be described like a channel strip;
// absolute paths such as /headamp/NNN are kept as is.
func ParsePreset(text string) *Doc { return parse(text, PresetPrefix) }

func parse(text, prefix string) *Doc {
	d := &Doc{byPath: map[string]int{}}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, raw := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			if d.Header == "" && len(d.Lines) == 0 {
				d.Header = trimmed
			}
			continue
		}
		if !strings.HasPrefix(trimmed, "/") {
			continue
		}
		toks := Tokenize(trimmed)
		if len(toks) == 0 {
			continue
		}
		path := toks[0]
		if prefix != "" && !strings.HasPrefix(path, "/headamp/") {
			path = prefix + path
		}
		l := Line{Path: path, Args: toks[1:], Raw: strings.TrimRight(raw, " \t")}
		if i, ok := d.byPath[path]; ok {
			d.Lines[i] = l // last one wins, as on the console
			continue
		}
		d.byPath[path] = len(d.Lines)
		d.Lines = append(d.Lines, l)
	}
	return d
}

// Get returns the arguments for a path, or nil if the path is absent.
func (d *Doc) Get(path string) []string {
	if d == nil {
		return nil
	}
	if i, ok := d.byPath[path]; ok {
		return d.Lines[i].Args
	}
	return nil
}

// Has reports whether the path is present.
func (d *Doc) Has(path string) bool {
	if d == nil {
		return false
	}
	_, ok := d.byPath[path]
	return ok
}

// Arg returns argument i of path, or "" when missing.
func (d *Doc) Arg(path string, i int) string {
	a := d.Get(path)
	if i < len(a) {
		return a[i]
	}
	return ""
}

// Tokenize splits a line on whitespace, keeping double-quoted strings
// together and removing the quotes.
func Tokenize(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote, have := false, false
	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
			have = true
		case !inQuote && (r == ' ' || r == '\t'):
			if have {
				out = append(out, cur.String())
				cur.Reset()
				have = false
			}
		default:
			cur.WriteRune(r)
			have = true
		}
	}
	if have {
		out = append(out, cur.String())
	}
	return out
}
