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
	DotShell    Dot = iota // plain shell: no glyph
	DotClaude              // Claude idle in the window being viewed: lavender
	DotNeedsYou            // Claude idle in another window: yellow
	DotBusy                // Claude working: spinner
)

// Row is one window.
type Row struct {
	ID       string // "@3"
	Index    int
	Name     string
	Branch   string // git branch of the window's folder, if any
	Folder   string // "~/sub/path" or an absolute path; "" for home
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

// Expanded reports whether the frame is the wide view (a second line for
// rows that have one, when they fit). Anything nearer ExpandedWidth than
// CollapsedWidth is.
func (v View) Expanded() bool { return v.Width >= (CollapsedWidth+ExpandedWidth)/2 }

// bordered: the hover overlay spends its last column on an edge.
func (v View) bordered() bool { return v.Expanded() && !v.Pinned }

// inner is the width rows are drawn in, the overlay edge excluded.
func (v View) inner() int {
	if v.bordered() {
		return v.Width - 1
	}
	return v.Width
}

// Geometry is where things are on screen.
type Geometry struct {
	RowY    []int // first line of each visible row
	RowH    []int // lines of each visible row: 1, or 2 expanded with a detail
	PlusY   int   // -1 when there is no room
	FooterY int
}

const (
	topPad      = 1
	footerLines = 2 // separator + session line
	// prefixW is "▌12● " for numbers up to two digits: bar, number (2),
	// status glyph, space. The name starts in the next column.
	prefixW = 5
)

// prefixWidth is prefixW, plus the cells a number of three or more digits
// pushes the row by.
func prefixWidth(r Row) int {
	return prefixW + max(0, len(strconv.Itoa(r.Index))-2)
}

// Layout computes the geometry. Collapsed, every row is one line.
// Expanded, a row takes a second line only when it has something to show
// there (see rowLines); if those rows would not fit, every row takes one.
// Rows that still do not fit are cut.
func Layout(v View) Geometry {
	g := Geometry{PlusY: -1}
	g.FooterY = max(0, v.Height-footerLines)
	avail := g.FooterY - topPad - 1 // one line for "+"
	n := len(v.Rows)
	hs := make([]int, n)
	total := 0
	for i, r := range v.Rows {
		hs[i] = 1
		if v.Expanded() {
			hs[i] = v.rowLines(r)
		}
		total += hs[i]
	}
	if total > avail {
		for i := range hs {
			hs[i] = 1
		}
	}
	y := topPad
	for i := 0; i < n; i++ {
		if y+hs[i] > g.FooterY {
			break
		}
		g.RowY = append(g.RowY, y)
		g.RowH = append(g.RowH, hs[i])
		y += hs[i]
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
		if y >= ry && y < ry+g.RowH[i] {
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

// dotGlyph is the status column: blank for a plain shell.
func dotGlyph(r Row, spin int) (string, string) {
	switch r.Dot {
	case DotBusy:
		return string(spinner[spin%len(spinner)]), Peach
	case DotNeedsYou:
		return "●", Yellow
	case DotClaude:
		return "●", Lavender
	}
	return " ", ""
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
	bordered := v.bordered()
	w := v.inner()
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
		two := g.RowH[i] == 2
		l1, l2 := v.rowExpanded(i, r, bg, w, two)
		out[y] = wrap(l1)
		if two && y+1 < len(out) {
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
		// "+" sits in the status column, its label in the name column.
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

// prefix is the first prefixWidth(r) cells of a row: the active bar, the
// window number right-aligned in two cells, the status glyph and a space.
// The same columns in both widths, so the eye learns one position.
func (v View) prefix(r Row, num style) []seg {
	dot, dotFg := dotGlyph(r, v.Spin)
	return []seg{
		bar(r.Active),
		{numCell(r.Index), num},
		{dot, style{fg: dotFg, bold: r.Dot == DotNeedsYou}},
		{" ", style{}},
	}
}

// numCell is the window number right-aligned in two cells; a longer one
// is kept whole and pushes the rest of the row right.
func numCell(n int) string {
	s := strconv.Itoa(n)
	if len(s) < 2 {
		return " " + s
	}
	return s
}

// rowCollapsed is `▌12● name…   !`: the name runs to the last column, or
// to the one before the badge. The fallback-name marker is not shown here.
func (v View) rowCollapsed(i int, r Row, base string, w int) string {
	bg := v.rowBg(i, r, base)
	num, name := v.rowStyles(i, r)
	segs := v.prefix(r, num)
	pw := prefixWidth(r)
	if v.Edit != nil && v.Edit.Row == i {
		return line(w, bg, append(segs, editSegs(v.Edit, w-pw)...)...)
	}
	mark, markFg := badgeGlyph(r.Badge)
	nameW := max(0, w-pw-Width(mark))
	segs = append(segs, seg{pad(sanitize(r.Name), nameW), name})
	if mark != "" {
		segs = append(segs, seg{mark, style{fg: markFg, bold: true}})
	}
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

// detailText is the second line of an expanded row when the name does
// not need it: `on <branch>`, else the folder shortened from the left.
func detailText(r Row, w int) string {
	if r.Branch != "" {
		return Truncate("on "+sanitize(r.Branch), w)
	}
	return TruncateLeft(sanitize(r.Folder), w)
}

// expandedWidths are the cells for the name on the first line and for
// the second line of an expanded row drawn in w cells.
func expandedWidths(r Row, w int) (nameW, restW int) {
	_, mkW := marks(r)
	pw := prefixWidth(r)
	return max(0, w-pw-1-max(mkW, 1)), max(0, w-pw-1)
}

// rowLines is 2 when an expanded row has a second line worth drawing: the
// rest of a wrapped name, a branch, or a folder other than home.
func (v View) rowLines(r Row) int {
	nameW, restW := expandedWidths(r, v.inner())
	if Width(sanitize(r.Name)) > nameW || detailText(r, restW) != "" {
		return 2
	}
	return 1
}

// rowExpanded is `▌12● name     ⌁ B` over the folder/branch. A name too
// long for the first line wraps onto the second at a word boundary
// (replacing folder/branch) and is cut with … only past that. With one
// line for the row (two != true) the name is cut on the first.
func (v View) rowExpanded(i int, r Row, base string, w int, two bool) (string, string) {
	bg := v.rowBg(i, r, base)
	num, nameSt := v.rowStyles(i, r)
	segs := v.prefix(r, num)
	nameW, restW := expandedWidths(r, w)
	// Second line: the bar, then text under the name.
	l2 := []seg{bar(r.Active), {repeat(" ", prefixWidth(r)-1), style{}}}
	detail := seg{detailText(r, restW), style{fg: Overlay1}}
	if v.Edit != nil && v.Edit.Row == i {
		segs = append(segs, editSegs(v.Edit, restW)...)
		return line(w, bg, segs...), line(w, bg, append(l2, detail)...)
	}
	mk, mkW := marks(r)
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
