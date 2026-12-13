package console

import (
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"baselinemgr/internal/x32"
)

// fakeX32 is a tiny simulated console: it answers /xinfo and /node from a
// scene, and applies "/" text lines to it.
type fakeX32 struct {
	conn  *net.UDPConn
	mu    sync.Mutex
	state map[string]string // path -> full line
	sets  int
}

func newFake(t *testing.T, scene string) *fakeX32 {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeX32{conn: conn, state: map[string]string{}}
	for _, l := range x32.Parse(scene).Lines {
		f.state[l.Path] = strings.TrimSpace(l.Raw)
	}
	go f.serve()
	t.Cleanup(func() { conn.Close() })
	return f
}

func (f *fakeX32) serve() {
	buf := make([]byte, 65536)
	for {
		n, from, err := f.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		addr, args, err := decode(buf[:n])
		if err != nil {
			continue
		}
		f.mu.Lock()
		switch addr {
		case "/xinfo":
			f.conn.WriteToUDP(encode("/xinfo", "127.0.0.1", "Fake X32", "X32", "4.06"), from)
		case "/node":
			if line, ok := f.state["/"+args[0]]; ok {
				f.conn.WriteToUDP(encode("node", line+"\n"), from)
			}
		case "/":
			// Like the console, a line with fewer values only changes
			// the values it gives.
			toks := x32.Tokenize(args[0])
			line := args[0]
			if old, ok := f.state[toks[0]]; ok {
				oldToks := x32.Tokenize(old)
				rest := strings.Fields(old)
				if len(oldToks) > len(toks) && len(rest) >= len(oldToks)-len(toks) {
					line += " " + strings.Join(rest[len(rest)-(len(oldToks)-len(toks)):], " ")
				}
			}
			f.state[toks[0]] = line
			f.sets++
		}
		f.mu.Unlock()
	}
}

func baseline(t *testing.T) string {
	b, err := os.ReadFile("../../../scenes/BASELINE.scn")
	if err != nil {
		t.Skip("baseline scene not available")
	}
	return string(b)
}

func dial(t *testing.T, f *fakeX32) *Console {
	c, err := Dial(f.conn.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	c.Pace = 0
	c.Timeout = 200 * time.Millisecond
	t.Cleanup(func() { c.Close() })
	return c
}

func TestInfoAndCaptureRoundTrip(t *testing.T) {
	scene := baseline(t)
	f := newFake(t, scene)
	c := dial(t, f)

	info, err := c.Info()
	if err != nil || info.Name != "Fake X32" || info.Firmware != "4.06" {
		t.Fatalf("info = %+v, %v", info, err)
	}

	f.state["/ch/03/mix"] = `/ch/03/mix ON  -12.0 ON +0 OFF   -oo`
	got, err := c.Capture(x32.Parse(scene), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	groups := x32.Compare(x32.Parse(scene), x32.Parse(got), x32.Options{})
	if len(groups) != 1 || groups[0].ID != "ch/03" || groups[0].Changes[0].After != "−12.0 dB" {
		t.Fatalf("unexpected diff after capture: %+v", groups)
	}
	if !strings.HasPrefix(got, "#4.0#") {
		t.Fatal("header not kept")
	}
}

func TestLoadSceneVerifies(t *testing.T) {
	scene := baseline(t)
	f := newFake(t, "")
	c := dial(t, f)
	doc := x32.Parse(scene)
	bad, err := c.Load(doc, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) != 0 {
		t.Fatalf("mismatches: %v", bad[:min(3, len(bad))])
	}
	if f.sets != len(doc.Lines) {
		t.Fatalf("sent %d lines, want %d", f.sets, len(doc.Lines))
	}
	if f.state["/ch/01/config"] != `/ch/01/config "Synth" 1 BL 6` {
		t.Fatalf("name lost its quotes: %q", f.state["/ch/01/config"])
	}
}

func TestPresetToChannel(t *testing.T) {
	scene := baseline(t)
	f := newFake(t, scene)
	c := dial(t, f)
	preset := x32.ParsePreset("/eq/1 LShv 248.9 -0.75 1.4\n/headamp/032 +44.5 ON\n/config \"Kir Vox\" 1 WH\n")

	// Channel 12 is fed (via user input routing) by headamp 063.
	if _, err := c.Load(preset, 12, nil); err != nil {
		t.Fatal(err)
	}
	if f.state["/ch/12/eq/1"] != "/ch/12/eq/1 LShv 248.9 -0.75 1.4" {
		t.Fatalf("eq not applied: %q", f.state["/ch/12/eq/1"])
	}
	if f.state["/headamp/063"] != "/headamp/063 +44.5 ON" {
		t.Fatalf("headamp not re-pointed: %q", f.state["/headamp/063"])
	}
	if f.state["/headamp/032"] == "/headamp/032 +44.5 ON" {
		t.Fatal("wrong preamp changed")
	}

	text, err := c.Capture(preset, 12, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "/eq/1 LShv 248.9 -0.75 1.4\n/headamp/063 +44.5 ON\n/config \"Kir Vox\" 1 WH 25\n"
	if text != want {
		t.Fatalf("captured preset:\n%s\nwant:\n%s", text, want)
	}
}
