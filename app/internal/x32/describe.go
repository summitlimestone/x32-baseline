package x32

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Change is one setting that differs between two versions.
type Change struct {
	Section string `json:"section"` // "EQ", "Compressor", "Sends", ...
	Label   string `json:"label"`   // "Lo-Mid gain"
	Before  string `json:"before"`  // "−6.5 dB" ("—" when the setting did not exist)
	After   string `json:"after"`
	Delta   string `json:"delta,omitempty"` // "+3.5 dB"
	Trend   string `json:"trend,omitempty"` // "up" or "down"
}

// EQBand is one parametric EQ band.
type EQBand struct {
	Type string  `json:"type"`
	Freq float64 `json:"freq"`
	Gain float64 `json:"gain"`
	Q    float64 `json:"q"`
}

// EQState is everything needed to draw a strip's EQ curve.
type EQState struct {
	On        bool     `json:"on"`
	Bands     []EQBand `json:"bands"`
	HasLowCut bool     `json:"hasLowCut"`
	LowCut    bool     `json:"lowCut"`
	LowCutHz  float64  `json:"lowCutHz"`
	LowCutDB  float64  `json:"lowCutSlope"` // dB/octave
}

// Group is all the changes to one strip (channel, bus, DCA...) or area
// (console setup, outputs...).
// SortKey orders groups the way the console lays them out (channels, aux
// ins, FX returns, buses, matrices, mains, DCAs, then everything else).
func (g Group) SortKey() int { return g.order*1000 + g.num }

type Group struct {
	ID       string   `json:"id"`     // "ch/03", "bus/11", "config"
	Kind     string   `json:"kind"`   // "Ch", "Bus", "Console setup"
	Number   string   `json:"number"` // "3", "11–12", ""
	Name     string   `json:"name"`   // scribble strip name
	Color    string   `json:"color"`  // X32 colour code, e.g. "BLi"
	Changes  []Change `json:"changes"`
	EQBefore *EQState `json:"eqBefore,omitempty"`
	EQAfter  *EQState `json:"eqAfter,omitempty"`

	order  int
	num    int
	prefix string
	seen   map[string]bool
}

// Options tune Compare.
type Options struct {
	// Preset means the docs are channel presets (parsed with ParsePreset).
	Preset     bool
	PresetName string
	// Names is an extra document (normally the current baseline scene)
	// used to look up bus, DCA and channel names when the compared docs
	// do not contain them, as with presets.
	Names *Doc
}

type comparer struct {
	old, new *Doc
	opt      Options
	groups   map[string]*Group
	headamps map[int]string // headamp index -> group id
}

// Compare describes every difference between old and new. Either may be nil
// (for files that were added or deleted).
func Compare(old, new *Doc, opt Options) []Group {
	if old == nil {
		old = &Doc{byPath: map[string]int{}}
	}
	if new == nil {
		new = &Doc{byPath: map[string]int{}}
	}
	c := &comparer{old: old, new: new, opt: opt, groups: map[string]*Group{}}
	c.buildHeadampMap()

	if old.Header != new.Header && !opt.Preset {
		c.compareHeader()
	}

	var paths []string
	seen := map[string]bool{}
	for _, d := range []*Doc{new, old} {
		for _, l := range d.Lines {
			if !seen[l.Path] {
				seen[l.Path] = true
				paths = append(paths, l.Path)
			}
		}
	}
	for _, p := range paths {
		oa, na := old.Get(p), new.Get(p)
		op, np := old.Has(p), new.Has(p)
		if op == np && slices.Equal(oa, na) {
			continue
		}
		c.compareLine(p, oa, na, op, np)
	}

	var out []Group
	for _, g := range c.groups {
		if len(g.Changes) == 0 {
			continue
		}
		c.attachEQ(g)
		out = append(out, *g)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].order != out[j].order {
			return out[i].order < out[j].order
		}
		if out[i].num != out[j].num {
			return out[i].num < out[j].num
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// lookup returns arg i of path from new, then old, then the names doc.
func (c *comparer) lookup(path string, i int) string {
	for _, d := range []*Doc{c.new, c.old, c.opt.Names} {
		if d.Has(path) {
			return d.Arg(path, i)
		}
	}
	return ""
}

func (c *comparer) has(path string) bool {
	return c.new.Has(path) || c.old.Has(path) || c.opt.Names.Has(path)
}

var linkLine = map[string]string{
	"ch": "/config/chlink", "auxin": "/config/auxlink", "fxrtn": "/config/fxlink",
	"bus": "/config/buslink", "mtx": "/config/mtxlink",
}

func (c *comparer) linked(kind string, num int) bool {
	lp, ok := linkLine[kind]
	if !ok || num < 1 {
		return false
	}
	return c.lookup(lp, (num-1)/2) == "ON"
}

type ref struct {
	id    string
	kind  string
	num   int
	right bool   // even member of a linked pair
	hidx  int    // headamp index for /headamp/NNN lines
	rest  string // path below the strip, e.g. "eq/2"
}

func (c *comparer) resolve(path string) ref {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	head := parts[0]
	switch head {
	case "ch", "auxin", "fxrtn", "bus", "mtx":
		if len(parts) < 2 {
			break
		}
		num, _ := strconv.Atoi(parts[1])
		rest := strings.Join(parts[2:], "/")
		if c.opt.Preset && head == "ch" && num == 0 {
			return ref{id: "preset", kind: "preset", rest: rest}
		}
		r := ref{kind: head, num: num, rest: rest}
		if num%2 == 0 && c.linked(head, num) {
			r.num, r.right = num-1, true
		}
		r.id = fmt.Sprintf("%s/%02d", head, r.num)
		return r
	case "main":
		if len(parts) < 2 {
			break
		}
		return ref{id: "main/" + parts[1], kind: "main", rest: strings.Join(parts[2:], "/")}
	case "dca", "fx":
		if len(parts) < 2 {
			break
		}
		num, _ := strconv.Atoi(parts[1])
		return ref{id: fmt.Sprintf("%s/%d", head, num), kind: head, num: num, rest: strings.Join(parts[2:], "/")}
	case "headamp":
		idx := -1
		if len(parts) > 1 {
			idx, _ = strconv.Atoi(parts[1])
		}
		r := ref{id: "preamps", kind: "preamps", num: idx, hidx: idx, rest: "headamp"}
		if c.opt.Preset {
			r.id, r.kind = "preset", "preset"
		} else if id, ok := c.headamps[idx]; ok {
			r.id = id
			r.kind = strings.Split(id, "/")[0]
			r.num, _ = strconv.Atoi(strings.Split(id, "/")[1])
		}
		return r
	case "outputs":
		return ref{id: "outputs", kind: "outputs", rest: strings.Join(parts[1:], "/")}
	case "config":
		return ref{id: "config", kind: "config", rest: strings.Join(parts[1:], "/")}
	}
	return ref{id: "other", kind: "other", rest: path}
}

var kindOrder = map[string]int{
	"scene": 0, "preset": 1, "ch": 10, "auxin": 20, "fxrtn": 30, "bus": 40,
	"mtx": 50, "main": 60, "dca": 70, "fx": 80, "preamps": 85, "outputs": 90,
	"config": 95, "other": 99,
}

var kindLabel = map[string]string{
	"ch": "Ch", "auxin": "Aux In", "fxrtn": "FX Return", "bus": "Bus",
	"mtx": "Matrix", "dca": "DCA", "fx": "FX", "preamps": "Preamps",
	"outputs": "Outputs", "config": "Console setup", "other": "Other",
	"scene": "Scene", "preset": "Preset",
}

func (c *comparer) group(r ref) *Group {
	if g, ok := c.groups[r.id]; ok {
		return g
	}
	g := &Group{ID: r.id, Kind: kindLabel[r.kind], order: kindOrder[r.kind], num: r.num, seen: map[string]bool{}}
	switch r.kind {
	case "ch", "auxin", "fxrtn", "bus", "mtx":
		g.prefix = fmt.Sprintf("/%s/%02d", r.kind, r.num)
		g.Number = strconv.Itoa(r.num)
		if c.linked(r.kind, r.num) {
			g.Number = fmt.Sprintf("%d–%d", r.num, r.num+1)
		}
		g.Name = c.stripName(r.kind, r.num)
		g.Color = c.lookup(g.prefix+"/config", 2)
	case "main":
		g.prefix = "/" + r.id
		if r.id == "main/st" {
			g.Kind = "Main LR"
		} else {
			g.Kind = "Mono / Center"
		}
		g.Name = c.lookup(g.prefix+"/config", 0)
		g.Color = c.lookup(g.prefix+"/config", 2)
	case "dca":
		g.prefix = "/" + r.id
		g.Number = strconv.Itoa(r.num)
		g.Name = c.lookup(g.prefix+"/config", 0)
		g.Color = c.lookup(g.prefix+"/config", 2)
	case "fx":
		g.prefix = "/" + r.id
		g.Number = strconv.Itoa(r.num)
		g.Name = c.lookup(g.prefix, 0)
	case "preset":
		g.prefix = PresetPrefix
		g.Name = c.opt.PresetName
		g.Color = c.lookup(PresetPrefix+"/config", 2)
	}
	c.groups[r.id] = g
	return g
}

func (c *comparer) add(g *Group, ch Change, right bool) {
	key := ch.Section + "|" + ch.Label + "|" + ch.Before + "|" + ch.After
	if right {
		// A linked pair normally changes together; only show the right
		// side when it differs from the left.
		if g.seen[key] {
			return
		}
		ch.Label += " (right side)"
	}
	g.seen[key] = true
	g.Changes = append(g.Changes, ch)
}

func (c *comparer) compareHeader() {
	g := c.group(ref{id: "scene", kind: "scene"})
	ot, nt := Tokenize(c.old.Header), Tokenize(c.new.Header)
	labels := []string{"File version", "Scene name", "Scene notes", "Safe settings", "Scene flags"}
	n := max(len(ot), len(nt))
	for i := 0; i < n; i++ {
		a, b := at(ot, i), at(nt, i)
		if a == b {
			continue
		}
		label := "Scene header item " + strconv.Itoa(i+1)
		if i < len(labels) {
			label = labels[i]
		}
		c.add(g, Change{Section: "Scene", Label: label, Before: orDash(a, i < len(ot)), After: orDash(b, i < len(nt))}, false)
	}
}

func at(a []string, i int) string {
	if i < len(a) {
		return a[i]
	}
	return ""
}

func orDash(s string, present bool) string {
	if !present {
		return "—"
	}
	return s
}

type field struct {
	label string
	f     func(string) string
	delta string // "db", "hz", "ms", "num", ""
}

func (c *comparer) compareLine(path string, oa, na []string, op, np bool) {
	r := c.resolve(path)
	g := c.group(r)

	section, fields, ok := c.schema(r, path, max(len(oa), len(na)))
	if !ok {
		c.genericLine(g, r, path, oa, na, op, np)
		return
	}
	if fields == nil {
		return // deliberately ignored (mirrored data)
	}
	n := max(len(oa), len(na))
	for i := 0; i < n; i++ {
		a, b := at(oa, i), at(na, i)
		ap, bp := op && i < len(oa), np && i < len(na)
		if a == b && ap == bp {
			continue
		}
		f := field{label: fmt.Sprintf("value %d", i+1), f: raw}
		if i < len(fields) {
			f = fields[i]
		}
		ch := Change{Section: section, Label: f.label, Before: "—", After: "—"}
		if ap {
			ch.Before = f.f(a)
		}
		if bp {
			ch.After = f.f(b)
		}
		if ap && bp {
			ch.Delta, ch.Trend = delta(f.delta, a, b)
		}
		c.add(g, ch, r.right)
	}
}

func delta(kind, a, b string) (string, string) {
	trend := func(x, y float64) string {
		switch {
		case y > x:
			return "up"
		case y < x:
			return "down"
		}
		return ""
	}
	switch kind {
	case "db":
		x, ok1 := ParseLevel(a)
		y, ok2 := ParseLevel(b)
		if !ok1 || !ok2 {
			return "", ""
		}
		t := trend(x, y)
		if math.IsInf(x, 0) || math.IsInf(y, 0) {
			return "", t
		}
		d := y - x
		if d > 0 {
			return fmt.Sprintf("+%s dB", trimFloat(d, 2)), t
		}
		return "−" + trimFloat(-d, 2) + " dB", t
	case "hz":
		x, ok1 := ParseFreq(a)
		y, ok2 := ParseFreq(b)
		if !ok1 || !ok2 {
			return "", ""
		}
		return "", trend(x, y)
	case "ms", "num":
		x, ok1 := parseNum(a)
		y, ok2 := parseNum(b)
		if !ok1 || !ok2 {
			return "", ""
		}
		return "", trend(x, y)
	}
	return "", ""
}

var digits = regexp.MustCompile(`\d+`)

func (c *comparer) schema(r ref, path string, nargs int) (string, []field, bool) {
	kind := r.kind
	if kind == "preset" {
		kind = "ch"
	}
	if r.rest == "headamp" {
		name := HeadampName(r.hidx)
		return "Preamp", []field{
			{"Preamp gain · " + name, fmtGain, "db"},
			{"+48V phantom · " + name, fmtOnOff, ""},
		}, true
	}
	norm := digits.ReplaceAllString(r.rest, "N")

	switch kind {
	case "ch", "auxin", "fxrtn", "bus", "mtx", "main":
		return c.stripSchema(kind, r, norm, nargs)
	case "dca":
		switch norm {
		case "":
			return "Fader & mute", []field{{"DCA", fmtMuteState, ""}, {"DCA fader", fmtDB, "db"}}, true
		case "config":
			return "Name & color", nameFields(false), true
		}
	case "fx":
		switch norm {
		case "":
			return "Effect", []field{{"Effect type", raw, ""}}, true
		case "source":
			return "Effect", []field{{"Input L", raw, ""}, {"Input R", raw, ""}}, true
		case "par":
			fs := make([]field, nargs)
			for i := range fs {
				fs[i] = field{fmt.Sprintf("Parameter %d", i+1), raw, "num"}
			}
			return "Effect", fs, true
		}
	case "config":
		if strings.HasSuffix(r.rest, "link") {
			if fs := c.linkFields(r.rest, nargs); fs != nil {
				return "Stereo links", fs, true
			}
		}
	}
	return "", nil, false
}

func nameFields(withSource bool) []field {
	fs := []field{
		{"Name", fmtText, ""},
		{"Icon", fmtIcon, ""},
		{"Color", fmtColor, ""},
	}
	if withSource {
		fs = append(fs, field{"Input source", fmtSource, ""})
	}
	return fs
}

var (
	dynFields = []field{
		{"Compressor", fmtOnOff, ""},
		{"Compressor mode", enum(map[string]string{"COMP": "Compressor", "EXP": "Expander"}), ""},
		{"Detection", enum(map[string]string{"PEAK": "Peak", "RMS": "RMS"}), ""},
		{"Envelope", enum(map[string]string{"LIN": "Linear", "LOG": "Logarithmic"}), ""},
		{"Threshold", fmtGain, "db"},
		{"Ratio", fmtRatio, "num"},
		{"Knee", raw, "num"},
		{"Makeup gain", fmtGain, "db"},
		{"Attack", fmtMs, "ms"},
		{"Hold", fmtMs, "ms"},
		{"Release", fmtMs, "ms"},
		{"Position", enum(map[string]string{"PRE": "Pre-EQ", "POST": "Post-EQ"}), ""},
		{"Key source", raw, ""},
		{"Mix (wet/dry)", fmtPct, "num"},
		{"Auto time", fmtOnOff, ""},
	}
	gateFields = []field{
		{"Gate", fmtOnOff, ""},
		{"Gate mode", raw, ""},
		{"Gate threshold", fmtGain, "db"},
		{"Gate range", func(s string) string { return trimFloat(mustNum(s), 1) + " dB" }, "num"},
		{"Gate attack", fmtMs, "ms"},
		{"Gate hold", fmtMs, "ms"},
		{"Gate release", fmtMs, "ms"},
		{"Gate key source", raw, ""},
	}
)

// enum formats a value through a lookup table, falling back to the raw value.
func enum(m map[string]string) func(string) string {
	return func(s string) string {
		if v, ok := m[s]; ok {
			return v
		}
		return s
	}
}

func raw(s string) string { return s }

func filterFields(what string) []field {
	return []field{
		{what + " key filter", fmtOnOff, ""},
		{what + " key filter type", raw, ""},
		{what + " key filter frequency", fmtHz, "hz"},
	}
}

func (c *comparer) stripSchema(kind string, r ref, norm string, nargs int) (string, []field, bool) {
	switch norm {
	case "config":
		return "Name & color", nameFields(kind == "ch" || kind == "auxin"), true
	case "delay":
		return "Delay", []field{{"Delay", fmtOnOff, ""}, {"Delay time", fmtMs, "ms"}}, true
	case "preamp":
		if kind == "mtx" {
			return "Input", []field{{"Polarity", fmtPolarity, ""}}, true
		}
		return "Input", []field{
			{"Trim", fmtGain, "db"},
			{"Polarity", fmtPolarity, ""},
			{"Low cut (HPF)", fmtOnOff, ""},
			{"Low cut slope", fmtSlope, "num"},
			{"Low cut frequency", fmtHz, "hz"},
		}, true
	case "gate":
		return "Gate", gateFields, true
	case "gate/filter":
		return "Gate", filterFields("Gate"), true
	case "dyn":
		fs := slices.Clone(dynFields)
		if nargs == 14 { // matrix / main have no key source
			fs = slices.Delete(fs, 12, 13)
		}
		return "Compressor", fs, true
	case "dyn/filter":
		return "Compressor", filterFields("Compressor"), true
	case "insert":
		return "Insert", []field{
			{"Insert", fmtOnOff, ""},
			{"Insert position", enum(map[string]string{"PRE": "Pre", "POST": "Post"}), ""},
			{"Insert effect", raw, ""},
		}, true
	case "eq":
		return "EQ", []field{{"EQ", fmtOnOff, ""}}, true
	case "eq/N":
		n, _ := strconv.Atoi(strings.TrimPrefix(r.rest, "eq/"))
		b := bandName(kind, n)
		return "EQ", []field{
			{b + " type", fmtEQType, ""},
			{b + " frequency", fmtHz, "hz"},
			{b + " gain", fmtGain, "db"},
			{b + " Q (width)", raw, "num"},
		}, true
	case "mix":
		switch kind {
		case "mtx":
			return "Fader & mute", []field{{"Channel", fmtMuteState, ""}, {"Fader", fmtDB, "db"}}, true
		case "main":
			if r.id == "main/m" {
				return "Fader & mute", []field{{"Channel", fmtMuteState, ""}, {"Fader", fmtDB, "db"}}, true
			}
			return "Fader & mute", []field{{"Channel", fmtMuteState, ""}, {"Fader", fmtDB, "db"}, {"Balance", fmtPan, "num"}}, true
		}
		return "Fader & mute", []field{
			{"Channel", fmtMuteState, ""},
			{"Fader", fmtDB, "db"},
			{"Sent to Main LR", fmtYesNo, ""},
			{"Pan", fmtPan, "num"},
			{"Sent to Mono/Center", fmtYesNo, ""},
			{"Mono/Center level", fmtDB, "db"},
		}, true
	case "mix/on":
		return "Fader & mute", []field{{"Channel", fmtMuteState, ""}}, true
	case "mix/fader":
		return "Fader & mute", []field{{"Fader", fmtDB, "db"}}, true
	case "mix/st":
		return "Fader & mute", []field{{"Sent to Main LR", fmtYesNo, ""}}, true
	case "mix/pan":
		return "Fader & mute", []field{{"Pan", fmtPan, "num"}}, true
	case "mix/mono":
		return "Fader & mute", []field{{"Sent to Mono/Center", fmtYesNo, ""}}, true
	case "mix/mlevel":
		return "Fader & mute", []field{{"Mono/Center level", fmtDB, "db"}}, true
	case "mix/N":
		n, _ := strconv.Atoi(strings.TrimPrefix(r.rest, "mix/"))
		destKind := "bus"
		if kind == "bus" || kind == "main" {
			destKind = "mtx"
		}
		if n%2 == 0 && c.linked(destKind, n) {
			return "", nil, true // mirrors the odd send of the pair
		}
		dest := c.destLabel(destKind, n)
		return "Sends", []field{
			{"→ " + dest + " send", fmtOnOff, ""},
			{"→ " + dest + " level", fmtDB, "db"},
			{"→ " + dest + " pan", fmtPan, "num"},
			{"→ " + dest + " tap point", fmtTap, ""},
			{"→ " + dest + " pan follows channel", raw, ""},
		}, true
	case "grp":
		return "Groups", []field{
			{"DCA groups", c.fmtDCAs, ""},
			{"Mute groups", fmtMuteGroups, ""},
		}, true
	case "automix":
		return "Automix", []field{{"Automix group", raw, ""}, {"Automix weight", fmtGain, "db"}}, true
	}
	return "", nil, false
}

func bandName(kind string, n int) string {
	if kind == "ch" || kind == "auxin" || kind == "fxrtn" {
		names := []string{"", "Low", "Lo-Mid", "Hi-Mid", "High"}
		if n >= 1 && n <= 4 {
			return names[n]
		}
	}
	return fmt.Sprintf("Band %d", n)
}

func (c *comparer) destLabel(kind string, n int) string {
	label := "Bus"
	if kind == "mtx" {
		label = "Matrix"
	}
	num := strconv.Itoa(n)
	if n%2 == 1 && c.linked(kind, n) {
		num = fmt.Sprintf("%d–%d", n, n+1)
	}
	if name := c.stripName(kind, n); name != "" {
		return fmt.Sprintf("%s %s (%s)", label, num, name)
	}
	return label + " " + num
}

// stripName returns the scribble-strip name; for a linked pair named like
// "Vox L" / "Vox R" it returns the shared part, "Vox".
func (c *comparer) stripName(kind string, n int) string {
	clean := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	a := clean(c.lookup(fmt.Sprintf("/%s/%02d/config", kind, n), 0))
	if n%2 == 0 || !c.linked(kind, n) {
		return a
	}
	b := clean(c.lookup(fmt.Sprintf("/%s/%02d/config", kind, n+1), 0))
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	if common := strings.TrimSpace(a[:i]); len(common) >= 2 && i < len(a) {
		return common
	}
	return a
}

func (c *comparer) fmtDCAs(s string) string {
	b := bits(s)
	if len(b) == 0 {
		return "None"
	}
	var parts []string
	for _, n := range b {
		p := fmt.Sprintf("DCA %d", n)
		if name := c.lookup(fmt.Sprintf("/dca/%d/config", n), 0); name != "" {
			p += " (" + name + ")"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ", ")
}

func fmtMuteGroups(s string) string {
	b := bits(s)
	if len(b) == 0 {
		return "None"
	}
	var parts []string
	for _, n := range b {
		parts = append(parts, strconv.Itoa(n))
	}
	return "Mute group " + strings.Join(parts, ", ")
}

func (c *comparer) linkFields(rest string, nargs int) []field {
	names := map[string]string{"chlink": "Ch", "auxlink": "Aux In", "fxlink": "FX Return", "buslink": "Bus", "mtxlink": "Matrix"}
	label, ok := names[rest]
	if !ok {
		return nil
	}
	fs := make([]field, nargs)
	for i := range fs {
		fs[i] = field{fmt.Sprintf("%s %d–%d stereo link", label, i*2+1, i*2+2), fmtOnOff, ""}
	}
	return fs
}

var configLabels = map[string]string{
	"mute":           "Mute group master switches",
	"mono":           "Mono/Center mode",
	"solo":           "Solo / monitor settings",
	"talk":           "Talkback",
	"talk/A":         "Talkback A",
	"talk/B":         "Talkback B",
	"osc":            "Oscillator",
	"routing":        "Routing preset",
	"routing/IN":     "Input routing (inputs 1-8 / 9-16 / 17-24 / 25-32 / Aux)",
	"routing/AES50A": "AES50 A output routing",
	"routing/AES50B": "AES50 B output routing",
	"routing/CARD":   "Card (USB/recording) output routing",
	"routing/OUT":    "Local output routing",
	"routing/PLAY":   "Playback input routing",
	"userrout/in":    "User input routing",
	"userrout/out":   "User output routing",
	"tape":           "Tape / USB player",
	"amixenable":     "Automix enable",
	"linkcfg":        "Stereo link options",
}

func (c *comparer) genericLine(g *Group, r ref, path string, oa, na []string, op, np bool) {
	section := g.Kind
	label := r.rest
	switch r.kind {
	case "config":
		section = "Console setup"
		if l, ok := configLabels[r.rest]; ok {
			label = l
		} else if strings.HasPrefix(r.rest, "userctrl/") {
			label = "Assignable controls " + strings.TrimPrefix(r.rest, "userctrl/")
		}
	case "outputs":
		section = "Outputs"
		label = outputLabel(r.rest)
	case "other":
		label = path
	default:
		label = strings.ReplaceAll(r.rest, "/", " ")
	}
	if label == "" {
		label = path
	}
	ch := Change{Section: section, Label: label, Before: "—", After: "—"}
	if op {
		ch.Before = strings.Join(oa, " ")
	}
	if np {
		ch.After = strings.Join(na, " ")
	}
	c.add(g, ch, r.right)
}

func outputLabel(rest string) string {
	parts := strings.Split(rest, "/")
	names := map[string]string{"main": "Local output", "aux": "Aux output", "p16": "P16 (Ultranet) output", "aes": "AES output", "rec": "Rec output"}
	if len(parts) >= 2 {
		n, _ := strconv.Atoi(parts[1])
		l := names[parts[0]]
		if l == "" {
			l = parts[0]
		}
		l = fmt.Sprintf("%s %d", l, n)
		if len(parts) > 2 {
			l += " " + strings.Join(parts[2:], " ")
		}
		return l
	}
	return rest
}

var routeBlock = regexp.MustCompile(`^([A-Z]+)(\d+)-(\d+)$`)

// buildHeadampMap works out which channel each physical preamp feeds, using
// the input routing and channel sources, so preamp gain changes can be shown
// on the right channel.
func (c *comparer) buildHeadampMap() {
	c.headamps = map[int]string{}
	if c.opt.Preset {
		return
	}
	inputHead := inputHeadamps(c.lookup)
	assign := func(kind string, count int) {
		for n := 1; n <= count; n++ {
			p := fmt.Sprintf("/%s/%02d/config", kind, n)
			if !c.has(p) {
				continue
			}
			src, err := strconv.Atoi(c.lookup(p, 3))
			if err != nil || src < 1 || src > 32 {
				continue
			}
			h, ok := inputHead[src]
			if !ok {
				continue
			}
			if _, taken := c.headamps[h]; taken {
				continue
			}
			c.headamps[h] = c.resolve(p).id
		}
	}
	assign("ch", 32)
	assign("auxin", 8)
}

func (c *comparer) attachEQ(g *Group) {
	if g.prefix == "" {
		return
	}
	relevant := false
	for _, ch := range g.Changes {
		if ch.Section == "EQ" || strings.HasPrefix(ch.Label, "Low cut") {
			relevant = true
			break
		}
	}
	if !relevant {
		return
	}
	g.EQBefore = eqState(c.old, g.prefix)
	g.EQAfter = eqState(c.new, g.prefix)
}

func eqState(d *Doc, prefix string) *EQState {
	if !d.Has(prefix + "/eq") {
		return nil
	}
	s := &EQState{On: d.Arg(prefix+"/eq", 0) == "ON"}
	for i := 1; i <= 6; i++ {
		a := d.Get(fmt.Sprintf("%s/eq/%d", prefix, i))
		if len(a) < 4 {
			continue
		}
		f, _ := ParseFreq(a[1])
		gn, _ := ParseLevel(a[2])
		q, _ := parseNum(a[3])
		s.Bands = append(s.Bands, EQBand{Type: a[0], Freq: f, Gain: gn, Q: q})
	}
	if p := d.Get(prefix + "/preamp"); len(p) >= 5 {
		s.HasLowCut = true
		s.LowCut = p[2] == "ON"
		s.LowCutHz, _ = ParseFreq(p[4])
		s.LowCutDB, _ = parseNum(p[3])
	}
	return s
}

func mustNum(s string) float64 {
	v, _ := parseNum(s)
	return v
}

// inputHeadamps maps console input numbers (1-32) to the physical preamp
// (headamp index 0-127) feeding them, following /config/routing/IN and the
// user input routing.
func inputHeadamps(lookup func(path string, i int) string) map[int]int {
	inputHead := map[int]int{}
	for b := 0; b < 4; b++ {
		m := routeBlock.FindStringSubmatch(lookup("/config/routing/IN", b))
		if m == nil {
			continue
		}
		start, _ := strconv.Atoi(m[2])
		for k := 0; k < 8; k++ {
			in, src := b*8+k+1, start+k
			switch m[1] {
			case "AN":
				inputHead[in] = src - 1
			case "A":
				inputHead[in] = 32 + src - 1
			case "B":
				inputHead[in] = 80 + src - 1
			case "UIN":
				code, err := strconv.Atoi(lookup("/config/userrout/in", src-1))
				if err == nil && code >= 1 && code <= 128 {
					inputHead[in] = code - 1
				}
			}
		}
	}
	return inputHead
}

// HeadampFor returns the preamp feeding channel ch (1-32) according to the
// routing and channel source in d.
func HeadampFor(d *Doc, ch int) (int, bool) {
	src, err := strconv.Atoi(d.Arg(fmt.Sprintf("/ch/%02d/config", ch), 3))
	if err != nil || src < 1 || src > 32 {
		return 0, false
	}
	h, ok := inputHeadamps(d.Arg)[src]
	return h, ok
}
