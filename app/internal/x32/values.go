package x32

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ParseFreq converts X32 frequency notation ("2k89", "10k02", "173",
// "990.9") to Hz.
func ParseFreq(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if i := strings.IndexByte(s, 'k'); i >= 0 {
		whole, frac := s[:i], s[i+1:]
		if frac == "" {
			frac = "0"
		}
		v, err := strconv.ParseFloat(whole+"."+frac, 64)
		if err != nil {
			return 0, false
		}
		return v * 1000, true
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

// ParseLevel converts a dB value ("-5.2", "+0.0", "-oo") to a float.
// -oo becomes -Inf.
func ParseLevel(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "-oo" || s == "-inf" {
		return math.Inf(-1), true
	}
	v, err := strconv.ParseFloat(strings.TrimPrefix(s, "+"), 64)
	return v, err == nil
}

func parseNum(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimPrefix(strings.TrimSpace(s), "+"), 64)
	return v, err == nil
}

// minus uses a proper minus sign, which reads better in a UI.
func minus(s string) string { return strings.Replace(s, "-", "−", 1) }

func fmtDB(s string) string {
	v, ok := ParseLevel(s)
	if !ok {
		return s
	}
	if math.IsInf(v, -1) {
		return "−∞ dB"
	}
	if v > 0 {
		return fmt.Sprintf("+%.1f dB", v)
	}
	if v == 0 {
		return "0.0 dB"
	}
	return minus(fmt.Sprintf("%.1f dB", v))
}

func fmtGain(s string) string {
	v, ok := ParseLevel(s)
	if !ok {
		return s
	}
	switch {
	case math.IsInf(v, -1):
		return "−∞ dB"
	case v > 0:
		return fmt.Sprintf("+%s dB", trimFloat(v, 2))
	case v < 0:
		return "−" + trimFloat(-v, 2) + " dB"
	}
	return "0 dB"
}

func trimFloat(v float64, prec int) string {
	s := strconv.FormatFloat(v, 'f', prec, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// FormatHz formats a frequency for display.
func FormatHz(hz float64) string {
	if hz >= 1000 {
		return trimFloat(hz/1000, 2) + " kHz"
	}
	if hz >= 100 {
		return fmt.Sprintf("%.0f Hz", hz)
	}
	return trimFloat(hz, 1) + " Hz"
}

func fmtHz(s string) string {
	v, ok := ParseFreq(s)
	if !ok {
		return s
	}
	return FormatHz(v)
}

func fmtPan(s string) string {
	v, ok := parseNum(s)
	if !ok {
		return s
	}
	switch {
	case v == 0:
		return "Center"
	case v < 0:
		return fmt.Sprintf("L%.0f", -v)
	}
	return fmt.Sprintf("R%.0f", v)
}

func fmtMs(s string) string {
	v, ok := parseNum(s)
	if !ok {
		return s
	}
	return trimFloat(v, 1) + " ms"
}

func fmtPct(s string) string { return s + "%" }

func fmtRatio(s string) string {
	if _, ok := parseNum(s); ok {
		return s + ":1"
	}
	return s
}

func fmtOnOff(s string) string {
	switch s {
	case "ON":
		return "On"
	case "OFF":
		return "Off"
	}
	return s
}

func fmtYesNo(s string) string {
	switch s {
	case "ON":
		return "Yes"
	case "OFF":
		return "No"
	}
	return s
}

func fmtMuteState(s string) string {
	switch s {
	case "ON":
		return "On"
	case "OFF":
		return "MUTED"
	}
	return s
}

func fmtPolarity(s string) string {
	switch s {
	case "ON":
		return "Inverted (Ø)"
	case "OFF":
		return "Normal"
	}
	return s
}

func fmtSlope(s string) string { return s + " dB/oct" }

var colorNames = map[string]string{
	"OFF": "Black", "RD": "Red", "GN": "Green", "YE": "Yellow",
	"BL": "Blue", "MG": "Magenta", "CY": "Cyan", "WH": "White",
}

func fmtColor(s string) string {
	inv := strings.HasSuffix(s, "i")
	base := strings.TrimSuffix(s, "i")
	n, ok := colorNames[base]
	if !ok {
		return s
	}
	if inv {
		return n + " (inverted)"
	}
	return n
}

func fmtIcon(s string) string { return "Icon " + s }

var tapNames = map[string]string{
	"IN/LC": "Input", "<-EQ": "Pre-EQ", "EQ->": "Post-EQ",
	"PRE": "Pre-fader", "POST": "Post-fader", "GRP": "Subgroup",
}

func fmtTap(s string) string {
	if n, ok := tapNames[s]; ok {
		return n
	}
	return s
}

var eqTypeNames = map[string]string{
	"LCut": "Low cut", "LShv": "Low shelf", "PEQ": "Bell",
	"VEQ": "Vintage bell", "HShv": "High shelf", "HCut": "High cut",
}

func fmtEQType(s string) string {
	if n, ok := eqTypeNames[s]; ok {
		return n
	}
	return s
}

func fmtText(s string) string {
	if s == "" {
		return "(blank)"
	}
	return "“" + s + "”"
}

// fmtSource describes a channel / aux input source number.
func fmtSource(s string) string {
	n, err := strconv.Atoi(s)
	if err != nil {
		return s
	}
	switch {
	case n == 0:
		return "Off"
	case n <= 32:
		return fmt.Sprintf("Input %d", n)
	case n <= 38:
		return fmt.Sprintf("Aux In %d", n-32)
	case n == 39:
		return "USB L"
	case n == 40:
		return "USB R"
	case n <= 48:
		fx := (n - 41)
		side := "L"
		if fx%2 == 1 {
			side = "R"
		}
		return fmt.Sprintf("FX %d%s", fx/2+1, side)
	case n <= 64:
		return fmt.Sprintf("Bus %d", n-48)
	}
	return "Source " + s
}

// HeadampName describes a physical preamp by its index (000-127).
func HeadampName(idx int) string {
	switch {
	case idx < 32:
		return fmt.Sprintf("Local input %d", idx+1)
	case idx < 80:
		return fmt.Sprintf("Stage box A input %d", idx-31)
	case idx < 128:
		return fmt.Sprintf("Stage box B input %d", idx-79)
	}
	return fmt.Sprintf("Preamp %d", idx)
}

// bits parses "%00001001" into the set of 1-based positions that are on,
// counting from the right (so the rightmost bit is group 1).
func bits(s string) []int {
	s = strings.TrimPrefix(s, "%")
	var out []int
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '1' {
			out = append(out, len(s)-i)
		}
	}
	return out
}
