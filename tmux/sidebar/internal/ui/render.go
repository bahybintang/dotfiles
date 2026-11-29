// Package ui turns sidebar state into terminal lines and parses the
// terminal's input. Everything here is pure except term.go.
package ui

import (
	"strconv"
)

// Sidebar widths in terminal cells: the collapsed rail (and its tiled
// spacer), and the hover overlay (and the spacer while pinned). The app
// sizes panes with these; Render picks its layout from the width it gets.
const (
	CollapsedWidth = 16
	ExpandedWidth  = 32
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
	Clock         string // "15:04"; dropped first when the footer is short of room
	Spin          int    // spinner frame
	Hover         int    // row under the mouse, -1 none
	HoverPlus     bool
	DragFrom      int // -1 when not dragging
	DragTo        int
	Edit          *Edit
	Flash         string // badge kind while the rail flashes
	Pinned        bool
}

// Expanded reports whether the frame is the wide view (two lines per row
// when they fit). Anything nearer ExpandedWidth than CollapsedWidth is.
func (v View) Expanded() bool { return v.Width >= (CollapsedWidth+ExpandedWidth)/2 }

// Geometry is where things are on screen.
type Geometry struct {
	RowY    []int // first line of each visible row
	RowH    int   // lines per row: 1 collapsed or crowded, 2 expanded
	PlusY   int   // -1 when there is no room
	FooterY int
}

const (
	topPad      = 1
	footerLines = 2 // separator + session line
	prefixW     = 5 // " 1 ● ": number (2), space, dot, space
)

// Layout computes the geometry. Collapsed, every row is one line;
// expanded, two (name, then folder/branch or the rest of the name), unless
// the rows would not fit, in which case one. Rows that still do not fit
// are cut.
func Layout(v View) Geometry {
	g := Geometry{PlusY: -1, RowH: 1}
	g.FooterY = max(0, v.Height-footerLines)
	avail := g.FooterY - topPad - 1 // one line for "+"
	n := len(v.Rows)
	if v.Expanded() && n*2 <= avail {
		g.RowH = 2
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

// HitTest maps a cell (0-based) to a row or the "+" line, in the geometry
// of v (so in the layout the pointer is over: collapsed or expanded).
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
		if !v.Expanded() {
			out[y] = v.rowCollapsed(i, r, bg, w)
			continue
		}
		l1, l2 := v.rowExpanded(i, r, bg, w, g.RowH == 2)
		out[y] = wrap(l1)
		if g.RowH == 2 && y+1 < len(out) {
			out[y+1] = wrap(l2)
		}
	}
	if g.PlusY >= 0 {
		fg := Overlay0
		if v.HoverPlus {
			fg = Green
		}
		label := " new"
		if v.Expanded() {
			label = " new window"
		}
		// "+" sits in the dot column.
		out[g.PlusY] = wrap(line(w, bg,
			seg{"   ", style{}},
			seg{"+", style{fg: fg, bold: true}},
			seg{label, style{fg: fg}}))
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

func (v View) rowStyles(i int, r Row) (num, name style) {
	num, name = style{fg: Overlay1}, style{fg: Subtext1}
	switch {
	case r.Active:
		num, name = style{fg: Mauve, bold: true}, style{fg: Text, bold: true}
	case r.Dot == DotNeedsYou || r.Badge != "":
		name = style{fg: Text}
	case i == v.Hover:
		num = style{fg: Text}
	}
	if v.DragFrom == i {
		name = style{fg: Overlay0}
	}
	return num, name
}

// bar is the active row's mauve edge in column 0, or a blank.
func bar(active bool) seg {
	if active {
		return seg{"▌", style{fg: Mauve}}
	}
	return seg{" ", style{}}
}

// prefix is the first prefixW cells of a row: the window number
// right-aligned in two cells, the status dot and the spaces around it. A
// one-digit number leaves column 0 free for the active row's bar.
func (v View) prefix(r Row, num style) []seg {
	n := strconv.Itoa(r.Index)
	var segs []seg
	if Width(n) < 2 {
		segs = append(segs, bar(r.Active), seg{n, num})
	} else {
		segs = append(segs, seg{padLeft(n, 2), num})
	}
	dot, dotFg := dotGlyph(r, v.Spin)
	return append(segs,
		seg{" ", style{}},
		seg{dot, style{fg: dotFg, bold: r.Dot == DotNeedsYou}},
		seg{" ", style{}})
}

// rowCollapsed is ` N ● name…  B`: one mark in the last column, attention
// over done over the fallback-name marker.
func (v View) rowCollapsed(i int, r Row, base string, w int) string {
	bg := v.rowBg(i, r, base)
	num, name := v.rowStyles(i, r)
	segs := v.prefix(r, num)
	if v.Edit != nil && v.Edit.Row == i {
		return line(w, bg, append(segs, editSegs(v.Edit, w-prefixW)...)...)
	}
	mark, markFg := badgeGlyph(r.Badge)
	if mark == "" && r.Fallback {
		mark, markFg = "⌁", Surface2
	}
	nameW := max(0, w-prefixW-2)
	segs = append(segs,
		seg{pad(sanitize(r.Name), nameW), name},
		seg{" ", style{}},
		seg{pad(mark, 1), style{fg: markFg, bold: mark != "⌁"}})
	return line(w, bg, segs...)
}

// marks are the right-aligned glyphs of an expanded row: the dim
// fallback-name marker and the badge, both when both apply.
func marks(r Row) ([]seg, int) {
	var segs []seg
	n := 0
	if r.Fallback {
		segs = append(segs, seg{"⌁", style{fg: Surface2}})
		n++
	}
	if g, fg := badgeGlyph(r.Badge); g != "" {
		if n > 0 {
			segs = append(segs, seg{" ", style{}})
			n++
		}
		segs = append(segs, seg{g, style{fg: fg, bold: true}})
		n += Width(g)
	}
	return segs, n
}

// rowExpanded is ` N ● name     B` over the dim folder/branch. A name too
// long for the first line wraps onto the second at a word boundary
// (replacing folder/branch) and is cut with … only past that. With one
// line per row (two != true) the name is cut on the first.
func (v View) rowExpanded(i int, r Row, base string, w int, two bool) (string, string) {
	bg := v.rowBg(i, r, base)
	num, nameSt := v.rowStyles(i, r)
	segs := v.prefix(r, num)
	// Second line: the bar, then text under the name.
	l2 := []seg{bar(r.Active), {"    ", style{}}}
	restW := max(0, w-prefixW-1)
	detail := seg{Truncate(sanitize(r.Detail), restW), style{fg: Overlay0}}
	if v.Edit != nil && v.Edit.Row == i {
		segs = append(segs, editSegs(v.Edit, restW)...)
		return line(w, bg, segs...), line(w, bg, append(l2, detail)...)
	}
	mk, mkW := marks(r)
	nameW := max(0, w-prefixW-1-max(mkW, 1))
	name := sanitize(r.Name)
	first, rest := name, ""
	if two {
		first, rest = WrapName(name, nameW, restW)
	}
	segs = append(segs, seg{pad(first, nameW), nameSt}, seg{" ", style{}})
	if mkW == 0 {
		segs = append(segs, seg{" ", style{}})
	}
	segs = append(segs, mk...)
	if rest != "" {
		l2 = append(l2, seg{rest, nameSt})
	} else {
		l2 = append(l2, detail)
	}
	return line(w, bg, segs...), line(w, bg, l2...)
}

func border(bg string) string {
	return line(1, bg, seg{"│", style{fg: Surface0}})
}

func editSegs(e *Edit, w int) []seg {
	if w <= 0 {
		return nil
	}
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

// footer draws a separator and ` session  ⚠ N  ! N  HH:MM` on the last two
// lines, in both widths. When that does not fit, the gaps narrow, then the
// clock goes, then the session name is shortened.
func (v View) footer(out []string, w int, bg string, wrap func(string) string) {
	h := len(out)
	if h >= 2 {
		out[h-2] = wrap(line(w, bg, seg{" " + repeat("─", w-2) + " ", style{fg: Surface0}}))
	}
	out[h-1] = wrap(line(w, bg, v.footerInfo(w)...))
}

func (v View) footerInfo(w int) []seg {
	sess := sanitize(v.Session)
	var items []seg
	if v.Stale > 0 {
		items = append(items, seg{"⚠ " + strconv.Itoa(v.Stale), style{fg: Red, bold: true}})
	}
	if v.Attention > 0 {
		items = append(items, seg{"! " + strconv.Itoa(v.Attention), style{fg: Peach, bold: true}})
	}
	if v.Clock != "" {
		items = append(items, seg{v.Clock, style{fg: Overlay1}})
	}
	// right is the items with their gaps; rw its width, gap included
	// between the session and the first item.
	compose := func(items []seg, gap string) ([]seg, int) {
		var right []seg
		rw := 0
		for _, it := range items {
			right = append(right, seg{gap, style{}}, it)
			rw += len(gap) + Width(it.text)
		}
		return right, rw
	}
	try := [][]seg{items}
	if v.Clock != "" {
		try = append(try, items[:len(items)-1])
	}
	var right []seg
	rw := 0
	fits := false
	for _, its := range try {
		for _, gap := range []string{"  ", " "} {
			right, rw = compose(its, gap)
			if 1+Width(sess)+rw+1 <= w {
				fits = true
				break
			}
		}
		if fits {
			break
		}
	}
	sessW := w - 2 - rw
	name := pad(sess, max(0, sessW))
	if sessW == 1 && Width(sess) > 1 {
		// One cell: the initial reads better than a lone "…".
		for _, r := range sess {
			if RuneWidth(r) == 1 {
				name = string(r)
			}
			break
		}
	}
	segs := []seg{{" ", style{}}, {name, style{fg: Mauve, bold: true}}}
	segs = append(segs, right...)
	return append(segs, seg{" ", style{}})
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
