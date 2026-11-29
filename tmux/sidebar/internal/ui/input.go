package ui

import (
	"strconv"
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

// Input is a Mouse or a Key.
type Input struct {
	Mouse *Mouse
	Key   *Key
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
