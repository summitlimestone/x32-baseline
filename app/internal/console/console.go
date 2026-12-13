// Package console talks to a Behringer X32 over OSC (UDP port 10023).
//
// It uses two commands that work with the same text format as scene files:
//
//	/node ,s "ch/01/config"          -> node ,s "/ch/01/config \"Synth\" 1 BL 6\n"
//	/     ,s "/ch/01/config ..."      sets the parameters from a text line
//
// NOTE: written against the published X32 OSC protocol and tested against a
// simulated console only. Try it on a console that is not in use first.
package console

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"time"

	"baselinemgr/internal/x32"
)

const DefaultPort = 10023

// Console is a connection to one X32.
type Console struct {
	conn    *net.UDPConn
	Timeout time.Duration
	Retries int
	// Pace is the pause between writes so the console is not flooded.
	Pace time.Duration
}

// Info is the reply to /xinfo.
type Info struct {
	IP       string `json:"ip"`
	Name     string `json:"name"`
	Model    string `json:"model"`
	Firmware string `json:"firmware"`
}

// Dial connects to host ("192.168.1.50" or "192.168.1.50:10023").
func Dial(host string) (*Console, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, errors.New("no console address set")
	}
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, fmt.Sprint(DefaultPort))
	}
	addr, err := net.ResolveUDPAddr("udp4", host)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialUDP("udp4", nil, addr)
	if err != nil {
		return nil, err
	}
	return &Console{conn: conn, Timeout: 400 * time.Millisecond, Retries: 3, Pace: 2 * time.Millisecond}, nil
}

func (c *Console) Close() error { return c.conn.Close() }

// Info asks the console who it is.
func (c *Console) Info() (Info, error) {
	var info Info
	reply, err := c.request(encode("/xinfo"), func(addr string, args []string) bool { return addr == "/xinfo" })
	if err != nil {
		return info, fmt.Errorf("no answer from console: %w", err)
	}
	get := func(i int) string {
		if i < len(reply) {
			return reply[i]
		}
		return ""
	}
	return Info{IP: get(0), Name: get(1), Model: get(2), Firmware: get(3)}, nil
}

// Node reads one line, e.g. Node("/ch/01/eq/1") -> "/ch/01/eq/1 PEQ 124.7 +0.00 2.0".
func (c *Console) Node(path string) (string, error) {
	q := strings.TrimPrefix(path, "/")
	want := "/" + q
	reply, err := c.request(encode("/node", q), func(addr string, args []string) bool {
		if addr != "node" && addr != "/node" || len(args) == 0 {
			return false
		}
		got := x32.Tokenize(strings.TrimSpace(args[0]))
		return len(got) > 0 && got[0] == want
	})
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	return strings.TrimRight(reply[0], "\r\n\x00 "), nil
}

// Set sends one text line ("/ch/01/mix/fader -5.0" style) to the console.
func (c *Console) Set(line string) error {
	_, err := c.conn.Write(encode("/", strings.TrimSpace(line)))
	if c.Pace > 0 {
		time.Sleep(c.Pace)
	}
	return err
}

func (c *Console) request(msg []byte, match func(addr string, args []string) bool) ([]string, error) {
	buf := make([]byte, 65536)
	for attempt := 0; attempt <= c.Retries; attempt++ {
		if _, err := c.conn.Write(msg); err != nil {
			return nil, err
		}
		deadline := time.Now().Add(c.Timeout)
		for {
			c.conn.SetReadDeadline(deadline)
			n, err := c.conn.Read(buf)
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					break // retry
				}
				return nil, err
			}
			addr, args, err := decode(buf[:n])
			if err != nil {
				continue
			}
			if match(addr, args) {
				return args, nil
			}
		}
	}
	return nil, errors.New("timed out")
}

// Progress is called as work proceeds.
type Progress func(done, total int)

// Capture reads every parameter listed in template from the console and
// returns a new scene/preset text in the same layout. For presets, set
// channel to the console channel (1-32) and pass a preset template; preset
// paths are relative, and headamp lines are re-pointed at the preamp that
// currently feeds that channel.
func (c *Console) Capture(template *x32.Doc, channel int, progress Progress) (string, error) {
	var b strings.Builder
	if template.Header != "" {
		b.WriteString(template.Header + "\n")
	}
	head := -1
	if channel > 0 {
		var err error
		if head, err = c.channelHeadamp(channel); err != nil {
			head = -1
		}
	}
	total := len(template.Lines)
	for i, l := range template.Lines {
		path, rel := l.Path, ""
		if channel > 0 {
			if strings.HasPrefix(path, "/headamp/") {
				if head < 0 {
					continue
				}
				path = fmt.Sprintf("/headamp/%03d", head)
			} else {
				rel = strings.TrimPrefix(path, x32.PresetPrefix)
				path = fmt.Sprintf("/ch/%02d%s", channel, rel)
			}
		}
		line, err := c.Node(path)
		if err != nil {
			return "", err
		}
		if rel != "" {
			line = rel + strings.TrimPrefix(line, path)
		}
		b.WriteString(line + "\n")
		if progress != nil {
			progress(i+1, total)
		}
	}
	return b.String(), nil
}

// Mismatch is a parameter that did not read back as sent.
type Mismatch struct {
	Path string `json:"path"`
	Sent string `json:"sent"`
	Got  string `json:"got"`
}

// Load sends every line of doc to the console, then reads each back to
// verify. For presets pass channel (1-32): lines are sent to that channel
// and the preamp gain goes to whichever preamp currently feeds it.
func (c *Console) Load(doc *x32.Doc, channel int, progress Progress) ([]Mismatch, error) {
	head := -1
	if channel > 0 {
		head, _ = c.channelHeadamp(channel)
	}
	type item struct{ path, line string }
	var items []item
	for _, l := range doc.Lines {
		path := l.Path
		if channel > 0 {
			if strings.HasPrefix(path, "/headamp/") {
				if head < 0 {
					continue
				}
				path = fmt.Sprintf("/headamp/%03d", head)
			} else {
				path = fmt.Sprintf("/ch/%02d%s", channel, strings.TrimPrefix(path, x32.PresetPrefix))
			}
		}
		items = append(items, item{path, path + rawArgs(l.Raw)})
	}
	total := len(items) * 2
	for i, it := range items {
		if err := c.Set(it.line); err != nil {
			return nil, err
		}
		if progress != nil {
			progress(i+1, total)
		}
	}
	var bad []Mismatch
	for i, it := range items {
		got, err := c.Node(it.path)
		if err != nil {
			return bad, err
		}
		if !equalTokens(got, it.line) {
			bad = append(bad, Mismatch{Path: it.path, Sent: it.line, Got: got})
		}
		if progress != nil {
			progress(len(items)+i+1, total)
		}
	}
	return bad, nil
}

func (c *Console) channelHeadamp(ch int) (int, error) {
	var text strings.Builder
	for _, p := range []string{"/config/routing/IN", "/config/userrout/in", fmt.Sprintf("/ch/%02d/config", ch)} {
		l, err := c.Node(p)
		if err != nil {
			return -1, err
		}
		text.WriteString(l + "\n")
	}
	h, ok := x32.HeadampFor(x32.Parse(text.String()), ch)
	if !ok {
		return -1, errors.New("channel has no preamp")
	}
	return h, nil
}

// rawArgs returns the line text after the path, exactly as written in the
// file (so names keep their quotes).
func rawArgs(raw string) string {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexAny(raw, " \t"); i >= 0 {
		return raw[i:]
	}
	return ""
}

func equalTokens(a, b string) bool {
	ta, tb := x32.Tokenize(a), x32.Tokenize(b)
	if len(ta) != len(tb) {
		return false
	}
	for i := range ta {
		if ta[i] != tb[i] {
			return false
		}
	}
	return true
}

// --- minimal OSC encoding ---

func pad(b *bytes.Buffer, s string) {
	b.WriteString(s)
	b.WriteByte(0)
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
}

// encode builds an OSC message whose arguments are all strings.
func encode(addr string, args ...string) []byte {
	var b bytes.Buffer
	pad(&b, addr)
	pad(&b, ","+strings.Repeat("s", len(args)))
	for _, a := range args {
		pad(&b, a)
	}
	return b.Bytes()
}

func readString(p []byte) (string, []byte, error) {
	i := bytes.IndexByte(p, 0)
	if i < 0 {
		return "", nil, errors.New("bad OSC string")
	}
	s := string(p[:i])
	n := (i + 4) &^ 3
	if n > len(p) {
		n = len(p)
	}
	return s, p[n:], nil
}

// decode parses an OSC message, converting every argument to a string.
func decode(p []byte) (string, []string, error) {
	addr, p, err := readString(p)
	if err != nil {
		return "", nil, err
	}
	if len(p) == 0 {
		return addr, nil, nil
	}
	tags, p, err := readString(p)
	if err != nil || !strings.HasPrefix(tags, ",") {
		return "", nil, errors.New("bad OSC type tags")
	}
	var args []string
	for _, t := range tags[1:] {
		switch t {
		case 's':
			var s string
			if s, p, err = readString(p); err != nil {
				return "", nil, err
			}
			args = append(args, s)
		case 'i':
			if len(p) < 4 {
				return "", nil, errors.New("short int")
			}
			args = append(args, fmt.Sprint(int32(binary.BigEndian.Uint32(p))))
			p = p[4:]
		case 'f':
			if len(p) < 4 {
				return "", nil, errors.New("short float")
			}
			args = append(args, fmt.Sprint(math.Float32frombits(binary.BigEndian.Uint32(p))))
			p = p[4:]
		case 'b':
			if len(p) < 4 {
				return "", nil, errors.New("short blob")
			}
			n := int(binary.BigEndian.Uint32(p))
			p = p[4:]
			n4 := (n + 3) &^ 3
			if n4 > len(p) {
				return "", nil, errors.New("short blob")
			}
			args = append(args, string(p[:n]))
			p = p[n4:]
		default:
			return "", nil, fmt.Errorf("unsupported OSC type %q", t)
		}
	}
	return addr, args, nil
}
