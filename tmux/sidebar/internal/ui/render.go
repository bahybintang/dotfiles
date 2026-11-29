// Package ui turns sidebar state into terminal lines and parses the
// terminal's input. Everything here is pure except term.go.
package ui

import (
	"strconv"
)

// Dot is a window's status indicator.
type Dot int

const (
	DotShell    Dot = iota // plain shell: dim
	DotClaude              // Claude idle in the window being viewed
	DotNeedsYou            // Claude idle in another window
	DotBusy                // Claude working: spinner
)

// Row is one window.
type Row struct {
	ID       string // "@3"
	Index    int
	Name     string
	Detail   string // folder basename or " branch"
	Active   bool
	Badge    string // "done" | "attention" | ""
	Fallback bool   // name came from a fallback namer: dim ⌁
	Dot      Dot
}

// Edit is an inline rename in progress.
type Edit struct {
	Row    int
	Text   []rune
	Cursor int
}

// View is everything one frame needs.
type View struct {
	Width, Height int
	Rows          []Row
	Session       string
	Stale         int
	Attention     int
	Clock         string // "15:04"; expanded only
	Spin          int    // spinner frame
	Hover         int    // row under the mouse, -1 none
	HoverPlus     bool
	DragFrom      int // -1 when not dragging
	DragTo        int
	Edit          *Edit
	Flash         string // badge kind while the rail flashes
	Pinned        bool
}

// Expanded reports whether the frame is the wide view.
func (v View) Expanded() bool { return v.Width >= 12 }

// Geometry is where things are on screen.
type Geometry struct {
	RowY    []int // first line of each visible row
	RowH    int
	PlusY   int // -1 when there is no room
	FooterY int
}

const topPad = 1

func (v View) footerLines() int {
	if v.Expanded() {
		return 2
	}
	n := 2 // separator + session initial
	if v.Stale > 0 {
		n++
	}
	if v.Attention > 0 {
		n++
	}
	return n
}

// Layout computes the geometry. Rows keep the same lines whether collapsed
// or expanded, so hovering does not move the row under the pointer.
func Layout(v View) Geometry {
	g := Geometry{PlusY: -1}
	// Collapsed and expanded footers differ in height; use the taller so the
	// row area is identical in both.
	fl := 4
	if v.Stale == 0 {
		fl--
	}
	if v.Attention == 0 {
		fl--
	}
	if fl < 2 {
		fl = 2
	}
	g.FooterY = v.Height - fl
	if g.FooterY < 0 {
		g.FooterY = 0
	}
	avail := g.FooterY - topPad - 1 // one line for "+"
	n := len(v.Rows)
	g.RowH = 2
	if n*2 > avail {
		g.RowH = 1
	}
	y := topPad
	for i := 0; i < n; i++ {
		if y+g.RowH > g.FooterY {
			break
		}
		g.RowY = append(g.RowY, y)
		y += g.RowH
	}
	if y < g.FooterY {
		g.PlusY = y
	}
	return g
}

// HitKind says what a click landed on.
type HitKind int

const (
	HitNone HitKind = iota
	HitRow
	HitPlus
)

// Hit is the result of HitTest.
type Hit struct {
	Kind HitKind
	Row  int
}

// HitTest maps a cell (0-based) to a row or the "+" line.
func HitTest(v View, x, y int) Hit {
	g := Layout(v)
	for i, ry := range g.RowY {
		if y >= ry && y < ry+g.RowH {
			return Hit{HitRow, i}
		}
	}
	if g.PlusY >= 0 && y == g.PlusY {
		return Hit{HitPlus, -1}
	}
	return Hit{}
}

func (v View) baseBg() string {
	switch v.Flash {
	case "done":
		return flashDoneBg
	case "attention":
		return flashAttnBg
	}
	return Mantle
}

func dotGlyph(r Row, spin int) (string, string) {
	switch r.Dot {
	case DotBusy:
		return string(spinner[spin%len(spinner)]), Peach
	case DotNeedsYou:
		return "●", Teal
	case DotClaude:
		return "●", Overlay1
	}
	return "·", Surface2
}

func badgeGlyph(b string) (string, string) {
	switch b {
	case "attention":
		return "!", Peach
	case "done":
		return "✓", Green
	}
	return "", ""
}

// Render returns exactly v.Height lines of exactly v.Width cells.
func Render(v View) []string {
	if v.Width <= 0 || v.Height <= 0 {
		return nil
	}
	g := Layout(v)
	bg := v.baseBg()
	w := v.Width
	bordered := v.Expanded() && !v.Pinned
	if bordered {
		w-- // the last column is the overlay's edge
	}
	wrap := func(l string) string {
		if bordered {
			return l + border(bg)
		}
		return l
	}
	out := make([]string, v.Height)
	blank := wrap(line(w, bg))
	for i := range out {
		out[i] = blank
	}
	for i, y := range g.RowY {
		r := v.Rows[i]
		var l1, l2 string
		if v.Expanded() {
			l1, l2 = v.rowExpanded(i, r, bg, w)
			l1, l2 = wrap(l1), wrap(l2)
		} else {
			l1, l2 = v.rowCollapsed(i, r, bg)
		}
		out[y] = l1
		if g.RowH == 2 && y+1 < len(out) {
			out[y+1] = l2
		}
	}
	if g.PlusY >= 0 {
		fg := Overlay0
		if v.HoverPlus {
			fg = Green
		}
		if v.Expanded() {
			out[g.PlusY] = wrap(line(w, bg,
				seg{"    ", style{}},
				seg{"+", style{fg: fg, bold: true}},
				seg{"  new window", style{fg: fg}}))
		} else {
			out[g.PlusY] = line(w, bg, seg{padLeft("+", w/2+1), style{fg: fg, bold: true}})
		}
	}
	v.footer(out, w, bg, wrap)
	return out
}

func (v View) rowBg(i int, r Row, base string) string {
	switch {
	case v.DragFrom >= 0 && i == v.DragTo && v.DragTo != v.DragFrom:
		return Surface1
	case r.Active:
		return Surface0
	case i == v.Hover:
		return hoverBg
	}
	return base
}

func (v View) rowExpanded(i int, r Row, base string, w int) (string, string) {
	bg := v.rowBg(i, r, base)
	bar := seg{" ", style{}}
	if r.Active {
		bar = seg{"▌", style{fg: Mauve}}
	}
	numSt := style{fg: Overlay1}
	nameSt := style{fg: Subtext1}
	if r.Active {
		numSt = style{fg: Mauve, bold: true}
		nameSt = style{fg: Text, bold: true}
	} else if r.Dot == DotNeedsYou || r.Badge != "" {
		nameSt = style{fg: Text}
	}
	if v.DragFrom == i {
		nameSt = style{fg: Overlay0}
	}
	dot, dotFg := dotGlyph(r, v.Spin)
	badge, badgeFg := badgeGlyph(r.Badge)
	nameW := w - 7 - 2
	segs := []seg{bar, {" ", style{}}, {padLeft(strconv.Itoa(r.Index), 2), numSt}, {" ", style{}}, {dot, style{fg: dotFg, bold: r.Dot == DotNeedsYou}}, {" ", style{}}}
	if v.Edit != nil && v.Edit.Row == i {
		segs = append(segs, editSegs(v.Edit, nameW+1)...)
	} else {
		name := sanitize(r.Name)
		if r.Fallback {
			name = Truncate(name, nameW-2)
			segs = append(segs, seg{name, nameSt}, seg{pad(" ⌁", nameW-Width(name)), style{fg: Surface2}})
		} else {
			segs = append(segs, seg{pad(name, nameW), nameSt})
		}
		segs = append(segs, seg{pad(badge, 1), style{fg: badgeFg, bold: true}}, seg{" ", style{}})
	}
	l1 := line(w, bg, segs...)
	bar2 := seg{" ", style{}}
	if r.Active {
		bar2 = seg{"▌", style{fg: Mauve}}
	}
	l2 := line(w, bg, bar2, seg{"      ", style{}}, seg{Truncate(sanitize(r.Detail), w-8), style{fg: Overlay0}})
	return l1, l2
}

func border(bg string) string {
	return line(1, bg, seg{"│", style{fg: Surface0}})
}

func editSegs(e *Edit, w int) []seg {
	text := e.Text
	// Scroll so the cursor stays visible.
	start := 0
	for Width(string(text[start:e.Cursor]))+1 > w && start < e.Cursor {
		start++
	}
	var segs []seg
	st := style{fg: Text, bg: Surface1}
	before := string(text[start:e.Cursor])
	segs = append(segs, seg{before, st})
	cur := " "
	after := ""
	if e.Cursor < len(text) {
		cur = string(text[e.Cursor])
		after = string(text[e.Cursor+1:])
	}
	segs = append(segs, seg{cur, style{fg: Base, bg: Lavender}})
	used := Width(before) + Width(cur)
	segs = append(segs, seg{pad(after, max(0, w-used)), st})
	return segs
}

func (v View) rowCollapsed(i int, r Row, base string) (string, string) {
	bg := v.rowBg(i, r, base)
	numSt := style{fg: Overlay1}
	if r.Active {
		bg = Mauve
		numSt = style{fg: Crust, bold: true}
	} else if i == v.Hover {
		numSt = style{fg: Text}
	}
	g, fg := badgeGlyph(r.Badge)
	if g == "" {
		g, fg = dotGlyph(r, v.Spin)
	}
	if r.Active {
		fg = Crust
	}
	numW := v.Width - 1
	l1 := line(v.Width, bg, seg{g, style{fg: fg, bold: true}}, seg{padLeft(strconv.Itoa(r.Index), numW), numSt})
	// The second line is free on the rail: the dim fallback-name marker
	// goes there, right-aligned under the number.
	l2 := line(v.Width, bg)
	if r.Fallback && v.Width >= 1 {
		mfg := Surface2
		if r.Active {
			mfg = Crust
		}
		l2 = line(v.Width, bg, seg{padLeft("⌁", v.Width), style{fg: mfg}})
	}
	return l1, l2
}

func (v View) footer(out []string, w int, bg string, wrap func(string) string) {
	h := len(out)
	if v.Expanded() {
		sep := line(w, bg, seg{" " + repeat("─", w-2) + " ", style{fg: Surface0}})
		var right []seg
		rw := 0
		if v.Stale > 0 {
			t := "⚠ " + strconv.Itoa(v.Stale) + " "
			right = append(right, seg{t, style{fg: Red, bold: true}})
			rw += Width(t)
		}
		if v.Attention > 0 {
			t := "! " + strconv.Itoa(v.Attention) + " "
			right = append(right, seg{t, style{fg: Peach, bold: true}})
			rw += Width(t)
		}
		if v.Clock != "" {
			right = append(right, seg{v.Clock + " ", style{fg: Overlay1}})
			rw += Width(v.Clock) + 1
		}
		info := append([]seg{{" ", style{}}, {pad(sanitize(v.Session), max(1, w-rw-1)), style{fg: Mauve, bold: true}}}, right...)
		if h >= 2 {
			out[h-2] = wrap(sep)
		}
		out[h-1] = wrap(line(w, bg, info...))
		return
	}
	lines := []string{line(v.Width, bg, seg{repeat("─", v.Width), style{fg: Surface0}})}
	if v.Stale > 0 {
		lines = append(lines, line(v.Width, bg, seg{padLeft("⚠", v.Width/2+1), style{fg: Red, bold: true}}))
	}
	if v.Attention > 0 {
		n := strconv.Itoa(v.Attention)
		if v.Attention > 9 {
			n = "+"
		}
		lines = append(lines, line(v.Width, bg, seg{padLeft("!"+n, v.Width-1), style{fg: Peach, bold: true}}))
	}
	initial := ""
	for _, r := range sanitize(v.Session) {
		initial = string(r)
		break
	}
	lines = append(lines, line(v.Width, bg, seg{padLeft(initial, v.Width/2+1), style{fg: Mauve, bold: true}}))
	start := h - len(lines)
	for i, l := range lines {
		if start+i >= 0 {
			out[start+i] = l
		}
	}
}

func repeat(s string, n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, 0, len(s)*n)
	for i := 0; i < n; i++ {
		b = append(b, s...)
	}
	return string(b)
}
