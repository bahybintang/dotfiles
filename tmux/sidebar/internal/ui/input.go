package ui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Button numbers in Mouse events.
const (
	ButtonLeft   = 0
	ButtonMiddle = 1
	ButtonRight  = 2
	ButtonNone   = 3
)

// Mouse is one SGR (1006) mouse report, 0-based coordinates.
type Mouse struct {
	Button int
	Press  bool // false = release
	Motion bool
	Wheel  int // -1 up, +1 down, 0 none
	X, Y   int
}

// Key is a keypress. Name is set for special keys, else Rune.
type Key struct {
	Rune rune
	// enter esc backspace delete left right up down home end tab
	// pgup pgdn ctrl-a ctrl-b ctrl-c ctrl-d ctrl-e ctrl-f ctrl-n ctrl-p
	// ctrl-u ctrl-w; focus-in and
	// focus-out are DECSET 1004 reports, not keys.
	Name string
}

// Input is a Mouse, a Key, or a terminal report: Bg is the terminal's
// default background ("rrggbb") answering an OSC 11 query, Theme a
// colour scheme change (DSR 997, mode 2031).
type Input struct {
	Mouse *Mouse
	Key   *Key
	Bg    string
	Theme bool
}

// Parse splits raw terminal input into events. rest is an incomplete
// sequence to prepend to the next read.
func Parse(b []byte) (evs []Input, rest []byte) {
	for len(b) > 0 {
		c := b[0]
		if c == 0x1b {
			if len(b) == 1 {
				evs = append(evs, Input{Key: &Key{Name: "esc"}})
				return evs, nil
			}
			if b[1] == ']' {
				// OSC, ended by BEL or ST: the OSC 11 reply.
				end, n := -1, 0
				for j := 2; j < len(b); j++ {
					if b[j] == 0x07 {
						end, n = j, 1
						break
					}
					if b[j] == 0x1b && j+1 < len(b) && b[j+1] == '\\' {
						end, n = j, 2
						break
					}
				}
				if end < 0 {
					if len(b) > 512 {
						b = b[2:] // not a reply: drop the introducer
						continue
					}
					return evs, b
				}
				if hex, ok := parseOSC11(string(b[2:end])); ok {
					evs = append(evs, Input{Bg: hex})
				}
				b = b[end+n:]
				continue
			}
			if b[1] != '[' && b[1] != 'O' {
				// Alt+key or a lone Esc followed by typing: report Esc.
				evs = append(evs, Input{Key: &Key{Name: "esc"}})
				b = b[1:]
				continue
			}
			// CSI: find the final byte.
			j := 2
			for j < len(b) && (b[j] < 0x40 || b[j] > 0x7e) {
				j++
			}
			if j >= len(b) {
				return evs, b
			}
			seq := b[2:j]
			final := b[j]
			b0 := b[1]
			b = b[j+1:]
			if len(seq) > 0 && seq[0] == '<' && (final == 'M' || final == 'm') {
				if m, ok := parseSGR(seq[1:], final == 'M'); ok {
					evs = append(evs, Input{Mouse: &m})
				}
				continue
			}
			if final == 'n' && (string(seq) == "?997;1" || string(seq) == "?997;2") {
				evs = append(evs, Input{Theme: true})
				continue
			}
			name := ""
			switch final {
			case 'A':
				name = "up"
			case 'B':
				name = "down"
			case 'I':
				if len(seq) == 0 && b0 == '[' {
					name = "focus-in"
				}
			case 'O':
				if len(seq) == 0 && b0 == '[' {
					name = "focus-out"
				}
			case 'C':
				name = "right"
			case 'D':
				name = "left"
			case 'H':
				name = "home"
			case 'F':
				name = "end"
			case '~':
				switch string(seq) {
				case "3":
					name = "delete"
				case "1", "7":
					name = "home"
				case "4", "8":
					name = "end"
				case "5":
					name = "pgup"
				case "6":
					name = "pgdn"
				}
			}
			if name != "" {
				evs = append(evs, Input{Key: &Key{Name: name}})
			}
			continue
		}
		switch c {
		case '\r', '\n':
			evs = append(evs, Input{Key: &Key{Name: "enter"}})
			b = b[1:]
			continue
		case 0x7f, 0x08:
			evs = append(evs, Input{Key: &Key{Name: "backspace"}})
			b = b[1:]
			continue
		case '\t':
			evs = append(evs, Input{Key: &Key{Name: "tab"}})
			b = b[1:]
			continue
		}
		if c < 0x20 {
			names := map[byte]string{1: "ctrl-a", 2: "ctrl-b", 3: "ctrl-c", 4: "ctrl-d", 5: "ctrl-e", 6: "ctrl-f", 14: "ctrl-n", 16: "ctrl-p", 18: "ctrl-r", 21: "ctrl-u", 23: "ctrl-w"}
			if n, ok := names[c]; ok {
				evs = append(evs, Input{Key: &Key{Name: n}})
			}
			b = b[1:]
			continue
		}
		if !utf8.FullRune(b) {
			return evs, b
		}
		r, size := utf8.DecodeRune(b)
		b = b[size:]
		evs = append(evs, Input{Key: &Key{Rune: r}})
	}
	return evs, nil
}

func parseSGR(p []byte, press bool) (Mouse, bool) {
	var nums [3]int
	k := 0
	start := 0
	for i := 0; i <= len(p); i++ {
		if i == len(p) || p[i] == ';' {
			if k >= 3 {
				return Mouse{}, false
			}
			n, err := strconv.Atoi(string(p[start:i]))
			if err != nil {
				return Mouse{}, false
			}
			nums[k] = n
			k++
			start = i + 1
		}
	}
	if k != 3 {
		return Mouse{}, false
	}
	cb := nums[0]
	m := Mouse{Press: press, X: nums[1] - 1, Y: nums[2] - 1}
	m.Motion = cb&32 != 0
	if cb&64 != 0 {
		m.Button = ButtonNone
		if cb&1 == 0 {
			m.Wheel = -1
		} else {
			m.Wheel = 1
		}
		return m, true
	}
	m.Button = cb & 3
	return m, true
}

// parseOSC11 reads an OSC 11 reply, "11;rgb:RRRR/GGGG/BBBB" (1 to 4 hex
// digits a channel), as "rrggbb".
func parseOSC11(body string) (string, bool) {
	rest, ok := strings.CutPrefix(body, "11;rgb:")
	if !ok {
		return "", false
	}
	ch := strings.Split(rest, "/")
	if len(ch) != 3 {
		return "", false
	}
	out := ""
	for _, c := range ch {
		if len(c) < 1 || len(c) > 4 {
			return "", false
		}
		v, err := strconv.ParseUint(c, 16, 16)
		if err != nil {
			return "", false
		}
		max := uint64(1)<<(4*len(c)) - 1
		out += fmt.Sprintf("%02x", v*255/max)
	}
	return out, true
}
