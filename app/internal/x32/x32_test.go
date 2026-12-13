package x32

import (
	"strings"
	"testing"
)

func TestParseFreq(t *testing.T) {
	for in, want := range map[string]float64{"2k89": 2890, "10k02": 10020, "5k5": 5500, "990.9": 990.9, "173": 173} {
		if got, ok := ParseFreq(in); !ok || got != want {
			t.Errorf("ParseFreq(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestTokenize(t *testing.T) {
	got := Tokenize(`/ch/01/config "Kir  Vox" 1 WH ""`)
	want := []string{"/ch/01/config", "Kir  Vox", "1", "WH", ""}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

const base = `#4.0# "BASELINE" "" %000000000 1
/config/chlink OFF OFF OFF OFF OFF OFF OFF OFF OFF OFF OFF OFF OFF OFF OFF OFF
/config/buslink OFF OFF OFF OFF ON OFF OFF OFF
/config/routing/IN A1-8 A9-16 A17-24 UIN1-8 AUX1-4
/config/userrout/in 64 0 0 0 5 6 161 162 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0
/ch/03/config "Keys" 1 BL 25
/ch/03/preamp +0.0 OFF ON 24  89
/ch/03/eq ON
/ch/03/eq/1 LShv 164.4 -7.00 2.0
/ch/03/mix ON  -8.7 ON +0 OFF   -oo
/ch/03/mix/09 ON  -1.0 +0 PRE 0
/ch/03/mix/10 ON  -1.0
/ch/03/grp %00001001 %000000
/bus/09/config "LS Vox  L" 71 CY
/bus/10/config "LS Vox  R" 71 CY
/dca/1/config "Band" 1 MG
/dca/4/config "KEYS" 1 BL
/headamp/063 +31.5 ON
`

func change(t *testing.T, gs []Group, id, label string) Change {
	t.Helper()
	for _, g := range gs {
		if g.ID != id {
			continue
		}
		for _, c := range g.Changes {
			if c.Label == label {
				return c
			}
		}
	}
	t.Fatalf("no change %q in %s: %+v", label, id, gs)
	return Change{}
}

func TestCompareDescribesLikeAnEngineer(t *testing.T) {
	edited := strings.NewReplacer(
		"-8.7", "-5.2",
		"/ch/03/mix/09 ON  -1.0", "/ch/03/mix/09 ON  -9.0",
		"/ch/03/mix/10 ON  -1.0", "/ch/03/mix/10 ON  -9.0",
		"LShv 164.4 -7.00", "LShv 164.4 -4.00",
		"%00001001", "%00000001",
		"/headamp/063 +31.5", "/headamp/063 +40.0",
	).Replace(base)
	gs := Compare(Parse(base), Parse(edited), Options{})
	if len(gs) != 1 || gs[0].Name != "Keys" || gs[0].Number != "3" {
		t.Fatalf("groups = %+v", gs)
	}
	if c := change(t, gs, "ch/03", "Fader"); c.Before != "−8.7 dB" || c.After != "−5.2 dB" || c.Delta != "+3.5 dB" || c.Trend != "up" {
		t.Errorf("fader = %+v", c)
	}
	if c := change(t, gs, "ch/03", "→ Bus 9–10 (LS Vox) level"); c.After != "−9.0 dB" {
		t.Errorf("send = %+v", c)
	}
	if c := change(t, gs, "ch/03", "DCA groups"); c.Before != "DCA 1 (Band), DCA 4 (KEYS)" || c.After != "DCA 1 (Band)" {
		t.Errorf("dca = %+v", c)
	}
	// Ch 3 source is input 25 -> UIN1 -> AES50A 32 -> headamp 063.
	if c := change(t, gs, "ch/03", "Preamp gain · Stage box A input 32"); c.Delta != "+8.5 dB" {
		t.Errorf("preamp = %+v", c)
	}
	if gs[0].EQBefore == nil || gs[0].EQAfter.Bands[0].Gain != -4 || gs[0].EQAfter.LowCutHz != 89 {
		t.Errorf("eq = %+v", gs[0].EQAfter)
	}
	if n := len(gs[0].Changes); n != 5 {
		t.Errorf("want 5 changes (linked even send hidden), got %d: %+v", n, gs[0].Changes)
	}
}

func TestComparePreset(t *testing.T) {
	old := ParsePreset("/mix/fader  +1.5\n/mix/09 ON -4.5 +0 PRE 0\n/config \"Kir Vox\" 1 WH\n")
	new := ParsePreset("/mix/fader  -2.0\n/mix/09 ON -4.5 +0 PRE 0\n/config \"Kir Vox\" 1 RD\n")
	gs := Compare(old, new, Options{Preset: true, PresetName: "Vox - Kirstie", Names: Parse(base)})
	if len(gs) != 1 || gs[0].ID != "preset" || gs[0].Name != "Vox - Kirstie" {
		t.Fatalf("groups = %+v", gs)
	}
	if c := change(t, gs, "preset", "Fader"); c.Delta != "−3.5 dB" {
		t.Errorf("fader = %+v", c)
	}
	if c := change(t, gs, "preset", "Color"); c.Before != "White" || c.After != "Red" {
		t.Errorf("colour = %+v", c)
	}
}

func TestCompareAddedFile(t *testing.T) {
	gs := Compare(nil, ParsePreset("/eq ON\n"), Options{Preset: true})
	if c := change(t, gs, "preset", "EQ"); c.Before != "—" || c.After != "On" {
		t.Fatalf("got %+v", c)
	}
}
