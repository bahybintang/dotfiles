// Package ui turns sidebar state into terminal lines and parses the
// terminal's input. Everything here is pure except term.go.
package ui

import (
	"strconv"
	"strings"
	"time"
)

// Sidebar widths in terminal cells: the collapsed rail (and its tiled
// spacer), and the hover overlay (and the spacer while pinned). The app
// sizes panes with these; Render picks its layout from the width it gets.
const (
	CollapsedWidth = 16
	ExpandedWidth  = 40
)

// Status is a pane's (or, at its highest, a window's) state. The order is
// the precedence: a window shows the highest of its panes.
type Status int

const (
	StatusNone  Status = iota // plain shell: no glyph
	StatusIdle                // Claude idle: ○
	StatusDone                // Claude finished, not visited yet: ✓
	StatusBusy                // Claude working: ● pulsing green
	StatusWait                // Claude waits for you (permission, question): ◐
	StatusError               // the turn failed: ✕
)

// PaneRow is one user pane of a window.
type PaneRow struct {
	ID       string // "%4"
	Name     string // its item line in a window with several panes
	Label    string // its item line as a window's only pane: "claude", a command, "" for an idle shell
	Status   Status
	Active   bool // the window's current pane
	Branch   string
	Folder   string // "~/sub/path" or absolute; "" for home
	Reason   string // @pane_wait_reason, with StatusWait or StatusError
	Prompt   string // the last prompt, or Claude's last reply
	Response bool   // Prompt is Claude's reply
	Claude   bool   // a Claude session runs in it
	Started  int64  // when the running turn started (unix seconds); 0 none
}

// Row is one window.
type Row struct {
	ID       string // "@3"
	Index    int
	Name     string
	Active   bool
	Fallback bool      // name came from a fallback namer: dim ⌁
	Status   Status    // the highest of its panes'
	Badge    string    // "attention" | "done" | "": for the flash and the footer
	Panes    []PaneRow // every user pane; a single one is the window's own item
}

func (r Row) multi() bool { return len(r.Panes) >= 2 }

// Edit is an inline rename in progress.
type Edit struct {
	Row    int
	Pane   int // -1: the window's name; else that pane's
	Text   []rune
	Cursor int
}

// Cursor is the keyboard cursor while the sidebar has focus.
type Cursor struct {
	Row  int
	Pane int // -1: the window
}

// Search is an open search line.
type Search struct {
	Query []rune
}

// View is everything one frame needs.
type View struct {
	Width, Height int
	Rows          []Row
	Session       string
	Stale         int
	Attention     int
	Clock         string    // "15:04"; dropped first when the footer is short of room
	Now           time.Time // for elapsed times; zero hides them
	Collapsed     bool      // the user collapsed the sidebar: the button expands it
	HoverButton   bool
	Spin          int // spinner frame
	Hover         int // row under the mouse, -1 none
	HoverPane     int // with Hover >= 0: -1 the window, else that pane's item
	HoverPlus     bool
	HoverSearch   bool
	DragFrom      int // -1 when not dragging
	DragTo        int
	Edit          *Edit
	Cursor        *Cursor // nil unless the sidebar has keyboard focus
	Search        *Search // nil unless a search is open
	Flash         string  // badge kind while the rail flashes
	Pinned        bool
}

// Expanded reports whether the frame is the wide view. Anything nearer
// ExpandedWidth than CollapsedWidth is.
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

// Columns. Expanded: the bar, the number in two cells, a gap, the window
// name at headerText; item lines put a tree glyph at treeCol, the status
// glyph at glyphCol and their text at textCol, which info lines share.
// Collapsed: "▎12 ⠋ name…".
const (
	headerText = 5
	treeCol    = 3
	glyphCol   = 5
	textCol    = 7
	railText   = 6
	rightPad   = 1 // the last cell of a line stays empty
	maxPrompt  = 2 // prompt preview lines
)

// Geometry is where things are on screen.
type Geometry struct {
	Lines    []Placed // every content line, top to bottom
	Width    int      // the frame it was laid out for
	Height   int
	SummaryY int // -1 when not drawn; the collapse button is on it
	ButtonX  int // the ‹ / › button's column on the summary line, -1 none
	SearchY  int // -1 when not drawn
	PlusY    int // -1 when there is no room (or a search is open)
	FooterY  int
	Level    int // how crowded: see the Level constants
	pieces   []piece
}

// Placed is one content line and what it belongs to.
type Placed struct {
	Y     int
	Hit   Hit
	Start bool // the first line of its block: a header, or an item's first line
}

// Crowding levels, in the order space is given up; rows that do not fit
// even without item lines are cut at the bottom.
const (
	LevelAiry      = iota
	LevelNoBlanks  // no blank lines between windows
	LevelNoDetails // no info lines (branch, status, prompt)
	LevelNoPanes   // window headers only
)

// RowY is the line of window i's header, -1 when not drawn.
func (g Geometry) RowY(i int) int {
	for _, l := range g.Lines {
		if l.Start && l.Hit == RowHit(i) {
			return l.Y
		}
	}
	return -1
}

// PaneY is the first line of pane j's item in window i, -1 when not drawn.
func (g Geometry) PaneY(i, j int) int {
	for _, l := range g.Lines {
		if l.Start && l.Hit == PaneHit(i, j) {
			return l.Y
		}
	}
	return -1
}

// BlockEnd is the last line of whatever h belongs to: a window's whole
// block, or a pane's item.
func (g Geometry) BlockEnd(h Hit) int {
	end := -1
	for _, l := range g.Lines {
		if l.Hit == h || (!h.IsPane() && h.Kind == HitRow && l.Hit.Kind == HitRow && l.Hit.Row == h.Row) {
			end = l.Y
		}
	}
	return end
}

// words is the open search's query, lowercased and split.
func (v View) words() []string {
	if v.Search == nil {
		return nil
	}
	return strings.Fields(strings.ToLower(string(v.Search.Query)))
}

// matchWords reports whether every word occurs in one of texts.
func matchWords(words []string, texts ...string) bool {
	hay := strings.ToLower(strings.Join(texts, "\x00"))
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// filtered is what the search leaves on screen. Without a search (or an
// empty query) everything is shown and everything matches.
type filtered struct {
	wins      []int   // rows shown, in order
	panes     [][]int // per row: items shown
	winMatch  []bool  // per row: the window itself matches (a cursor stop)
	paneMatch [][]bool
}

func (v View) filter() filtered {
	ws := v.words()
	n := len(v.Rows)
	f := filtered{panes: make([][]int, n), winMatch: make([]bool, n), paneMatch: make([][]bool, n)}
	for i, r := range v.Rows {
		f.paneMatch[i] = make([]bool, len(r.Panes))
		if r.multi() {
			f.winMatch[i] = matchWords(ws, r.Name)
			for j, p := range r.Panes {
				if matchWords(ws, p.Name, p.Branch, p.Folder) {
					f.paneMatch[i][j] = true
					f.panes[i] = append(f.panes[i], j)
				}
			}
		} else {
			texts := []string{r.Name}
			if len(r.Panes) == 1 {
				p := r.Panes[0]
				texts = append(texts, p.Branch, p.Folder, p.Label)
			}
			f.winMatch[i] = matchWords(ws, texts...)
			if f.winMatch[i] && len(r.Panes) == 1 {
				f.panes[i] = []int{0}
			}
		}
		if f.winMatch[i] || len(f.panes[i]) > 0 {
			f.wins = append(f.wins, i)
		}
	}
	return f
}

// piece is one drawable line of a window block.
type piece struct {
	kind     int // pieceHeader, pieceItem, pieceInfo
	row      int
	pane     int // -1 for the header
	text     string
	fg       string
	lastItem bool // the window's last item: └, and no │ under it
	nth      int  // line of its item: 0 the status line, 1 the next...
	paneIdx  int  // the pane drawn (also for a single pane, whose pane is -1)
}

const (
	pieceHeader = iota
	pieceItem
	pieceInfo
)

// infoLines are the lines under an item: `<BranchMark> branch` (or the folder),
// what it waits for (or why it failed), and two lines at most of its last
// prompt or of Claude's reply (`▷ …`); an idle Claude with neither says
// it is waiting for a prompt.
func (v View) infoLines(p PaneRow, w int) []piece {
	tw := max(0, w-textCol-rightPad)
	var out []piece
	switch {
	case p.Branch != "":
		out = append(out, piece{text: Truncate(BranchMark+" "+sanitize(p.Branch), tw), fg: Teal})
	case p.Folder != "":
		out = append(out, piece{text: TruncateLeft(sanitize(p.Folder), tw), fg: Overlay1})
	}
	switch p.Status {
	case StatusWait:
		out = append(out, piece{text: Truncate(sanitize(WaitLabel(p.Reason)), tw), fg: Yellow})
	case StatusError:
		r := p.Reason
		if r == "" {
			r = "error"
		}
		out = append(out, piece{text: Truncate(sanitize(WaitLabel(r)), tw), fg: Red})
	}
	pr := strings.Join(strings.Fields(sanitize(p.Prompt)), " ")
	switch {
	case pr != "" && p.Response:
		for k, l := range wrapLines(pr, tw-2, maxPrompt) {
			lead := "  "
			if k == 0 {
				lead = "▷ "
			}
			out = append(out, piece{text: lead + l, fg: Overlay1})
		}
	case pr != "":
		for _, l := range wrapLines(pr, tw, maxPrompt) {
			out = append(out, piece{text: l, fg: Overlay1})
		}
	case p.Claude && p.Status == StatusIdle:
		out = append(out, piece{text: Truncate("waiting for prompt…", tw), fg: Overlay0})
	}
	for k := range out {
		out[k].kind = pieceInfo
		out[k].nth = k + 1
	}
	return out
}

// wrapLines breaks s at word boundaries into at most n lines of w cells,
// the last cut with "…".
func wrapLines(s string, w, n int) []string {
	var out []string
	for s != "" && len(out) < n {
		if len(out) == n-1 {
			out = append(out, Truncate(s, w))
			break
		}
		first, _ := WrapName(s, w, 1<<30)
		if first == "" {
			break
		}
		out = append(out, first)
		s = strings.TrimLeft(strings.TrimPrefix(s, first), " ")
	}
	return out
}

// block is the lines of window i at a crowding level, the header first.
func (v View) block(i int, f filtered, level int) []piece {
	r := v.Rows[i]
	out := []piece{{kind: pieceHeader, row: i, pane: -1}}
	if !v.Expanded() || level >= LevelNoPanes {
		return out
	}
	w := v.inner()
	shown := f.panes[i]
	for k, j := range shown {
		p := r.Panes[j]
		last := k == len(shown)-1
		owner := j
		if !r.multi() {
			owner = -1 // a single pane's lines are the window's
		}
		var lines []piece
		if r.multi() || p.Label != "" || p.Status != StatusNone {
			lines = append(lines, piece{kind: pieceItem})
		}
		if level < LevelNoDetails {
			lines = append(lines, v.infoLines(p, w)...)
		}
		for n := range lines {
			lines[n].row, lines[n].pane, lines[n].lastItem, lines[n].paneIdx = i, owner, last, j
			if lines[n].kind == pieceItem {
				lines[n].nth = 0
			} else if lines[0].kind != pieceItem {
				lines[n].nth-- // no status line: the info lines move up
			}
		}
		out = append(out, lines...)
	}
	return out
}

// Layout computes the geometry. Expanded: the summary line, the search
// line, then one block per window (its header, then an item per pane with
// its info lines), a blank line between blocks and before "+". When that
// does not fit, the blank lines go first, then the info lines, then the
// items; blocks that still do not fit are cut. Collapsed: one line per
// window, blank lines between them while they fit.
func Layout(v View) Geometry {
	g := Geometry{Width: v.Width, Height: v.Height, SummaryY: -1, SearchY: -1, PlusY: -1, ButtonX: -1}
	g.FooterY = max(0, v.Height-footerLines)
	f := v.filter()
	top := 1
	if v.Expanded() {
		g.SummaryY, g.SearchY = 0, 1
		top = 2
	} else if v.Search != nil {
		g.SearchY = 0
	} else {
		g.SummaryY = 0
	}
	g.SummaryY, g.SearchY = min(g.SummaryY, g.FooterY-1), min(g.SearchY, g.FooterY-1)
	if g.SummaryY >= 0 {
		g.ButtonX = v.inner() - 1 - rightPad
	}
	if v.Expanded() && g.FooterY > top {
		top++ // a blank under the search line, given up with the others
	}
	plus := v.Search == nil
	blocks := func(level int) ([][]piece, int) {
		var bs [][]piece
		t := 0
		for k, i := range f.wins {
			b := v.block(i, f, level)
			bs = append(bs, b)
			if k > 0 && level < LevelNoBlanks {
				t++
			}
			t += len(b)
		}
		if plus {
			if len(f.wins) > 0 && level < LevelNoBlanks {
				t++
			}
			t++
		}
		if level >= LevelNoBlanks && v.Expanded() {
			t-- // the blank under the search line goes too
		}
		return bs, t
	}
	avail := g.FooterY - top
	bs, need := blocks(LevelAiry)
	for g.Level < LevelNoPanes && need > avail {
		g.Level++
		bs, need = blocks(g.Level)
	}
	y := top
	if g.Level >= LevelNoBlanks && v.Expanded() {
		y--
	}
	cut := false
	for k, b := range bs {
		if k > 0 && g.Level < LevelNoBlanks {
			y++
		}
		if y+1 > g.FooterY {
			cut = true
			break
		}
		for _, pc := range b {
			if y >= g.FooterY {
				cut = true
				break
			}
			h := RowHit(pc.row)
			if pc.pane >= 0 {
				h = PaneHit(pc.row, pc.pane)
			}
			start := pc.kind == pieceHeader || pc.kind == pieceItem
			if pc.kind == pieceInfo && pc.pane >= 0 && len(g.Lines) > 0 && g.Lines[len(g.Lines)-1].Hit != h {
				start = true
			}
			g.Lines = append(g.Lines, Placed{Y: y, Hit: h, Start: start})
			g.pieces = append(g.pieces, pc)
			y++
		}
		if cut {
			break
		}
	}
	if plus && !cut {
		if len(bs) > 0 && g.Level < LevelNoBlanks {
			y++
		}
		if y < g.FooterY {
			g.PlusY = y
		}
	}
	return g
}

const footerLines = 2 // separator + session line

// HitKind says what a click landed on.
type HitKind int

const (
	HitNone HitKind = iota
	HitRow          // a window's lines, or a pane's item (Pane >= 0)
	HitPlus
	HitSearch
	HitButton // the collapse / expand button
)

// Hit is the result of HitTest, and a cursor stop.
type Hit struct {
	Kind HitKind
	Row  int
	Pane int // HitRow: -1 the window, else the pane's item
}

// RowHit is a hit on window row i.
func RowHit(i int) Hit { return Hit{HitRow, i, -1} }

// PaneHit is a hit on pane j's item in window row i.
func PaneHit(i, j int) Hit { return Hit{HitRow, i, j} }

// IsPane reports whether h is a pane's item.
func (h Hit) IsPane() bool { return h.Kind == HitRow && h.Pane >= 0 }

// HitTest maps a cell (0-based) to what is drawn there, in the geometry
// of v (so in the layout the pointer is over: collapsed or expanded).
// Blank lines and the summary hit nothing.
func HitTest(v View, x, y int) Hit {
	return Layout(v).Hit(x, y)
}

// Hit maps a cell to what this geometry put there.
func (g Geometry) Hit(x, y int) Hit {
	if g.SummaryY >= 0 && y == g.SummaryY && g.ButtonX >= 0 && x >= g.ButtonX-1 && x <= g.ButtonX+1 {
		return Hit{HitButton, -1, -1}
	}
	for _, l := range g.Lines {
		if l.Y == y {
			return l.Hit
		}
	}
	if g.PlusY >= 0 && y == g.PlusY {
		return Hit{HitPlus, -1, -1}
	}
	if g.SearchY >= 0 && y == g.SearchY {
		return Hit{HitSearch, -1, -1}
	}
	return Hit{}
}

// Nav lists the keyboard cursor's stops in screen order: window headers
// and the items of windows with several panes, and while a search is
// open only the matching ones.
func Nav(v View) []Hit {
	g := Layout(v)
	f := v.filter()
	var out []Hit
	for k, l := range g.Lines {
		pc := g.pieces[k]
		switch {
		case pc.kind == pieceHeader && f.winMatch[pc.row]:
			out = append(out, l.Hit)
		case l.Start && l.Hit.IsPane() && f.paneMatch[pc.row][pc.pane]:
			out = append(out, l.Hit)
		}
	}
	return out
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

// pulse is the running glyph's colour ramp, stepped by the spinner tick:
// motion without a glyph that changes width.
var pulse = []string{Green, "b9eab4", "cdf0c8", "b9eab4", Green, "8fd08a", "7bbf76", "8fd08a"}

// statusGlyph is the glyph and colour of a status; blank for a shell.
func statusGlyph(s Status, spin int) (string, string) {
	switch s {
	case StatusWait:
		return "◐", Yellow
	case StatusBusy:
		return "●", pulse[spin%len(pulse)]
	case StatusDone:
		return "✓", Teal
	case StatusIdle:
		return "○", Overlay2
	case StatusError:
		return "✕", Red
	}
	return " ", ""
}

// WaitLabel is the line for what a pane waits for (or why it failed).
func WaitLabel(reason string) string {
	switch reason {
	case "", "notification":
		return "needs you"
	case "permission_prompt", "permission":
		return "permission required"
	case "elicitation_dialog", "elicitation_url_dialog":
		return "waiting for selection"
	case "permission_denied":
		return "permission denied"
	case "rate_limit":
		return "rate limit"
	}
	return reason
}

// Elapsed is d as "45s", "7m5s" or "1h2m" while running, else in whole
// minutes ("7m", "1h2m").
func Elapsed(d time.Duration, running bool) string {
	if d < 0 {
		d = 0
	}
	sec := int(d / time.Second)
	h, m, sc := sec/3600, sec%3600/60, sec%60
	switch {
	case h > 0 && m == 0:
		return strconv.Itoa(h) + "h"
	case h > 0:
		return strconv.Itoa(h) + "h" + strconv.Itoa(m) + "m"
	case !running:
		return strconv.Itoa(m) + "m"
	case m > 0:
		return strconv.Itoa(m) + "m" + strconv.Itoa(sc) + "s"
	}
	return strconv.Itoa(sc) + "s"
}

// Render returns exactly v.Height lines of exactly v.Width cells.
func Render(v View) []string {
	out, _ := RenderFrame(v)
	return out
}

// RenderFrame is Render plus the geometry it drew: clicks are hit-tested
// in it, so they cannot drift from what is on screen.
func RenderFrame(v View) ([]string, Geometry) {
	if v.Width <= 0 || v.Height <= 0 {
		return nil, Geometry{SummaryY: -1, SearchY: -1, PlusY: -1, ButtonX: -1}
	}
	g := Layout(v)
	f := v.filter()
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
	if g.SummaryY >= 0 {
		out[g.SummaryY] = wrap(v.summaryLine(w, bg, g.ButtonX))
	}
	if g.SearchY >= 0 {
		out[g.SearchY] = wrap(v.searchLine(w, bg))
	}
	for k, l := range g.Lines {
		pc := g.pieces[k]
		var segs []seg
		switch pc.kind {
		case pieceHeader:
			if v.Expanded() {
				segs = v.header(pc.row, w, !f.winMatch[pc.row])
			} else {
				segs = v.railRow(pc.row, w)
			}
		case pieceItem:
			segs = v.item(pc, w)
		case pieceInfo:
			segs = v.info(pc)
		}
		lbg := bg
		if v.cursorBlock(pc) {
			lbg = Surface0
		}
		out[l.Y] = wrap(line(w, lbg, segs...))
	}
	if g.PlusY >= 0 {
		fg := Overlay0
		if v.HoverPlus {
			fg = Green
		}
		label := "new"
		if v.Expanded() {
			label = "new window"
		}
		out[g.PlusY] = wrap(line(w, bg,
			seg{"  ", style{}},
			seg{"+", style{fg: fg, bold: true}},
			seg{"  " + label, style{fg: fg}}))
	}
	if v.Search != nil && len(Nav(v)) == 0 {
		if y := g.SearchY + 2; y < g.FooterY {
			out[y] = wrap(line(w, bg, seg{repeat(" ", headerText) + "no matches", style{fg: Overlay0}}))
		}
	}
	v.footer(out, w, bg, wrap)
	return out, g
}

// cursorBlock reports whether a line belongs to the keyboard cursor's
// block: the whole window for a window cursor, the item for a pane cursor.
func (v View) cursorBlock(pc piece) bool {
	c := v.Cursor
	return c != nil && c.Row == pc.row && (c.Pane < 0 || c.Pane == pc.pane)
}

// counts tallies windows and pane states for the summary line.
func (v View) counts() (wins, busy, wait, done, idle, failed int) {
	for _, r := range v.Rows {
		wins++
		for _, p := range r.Panes {
			switch p.Status {
			case StatusBusy:
				busy++
			case StatusWait:
				wait++
			case StatusDone:
				done++
			case StatusIdle:
				idle++
			case StatusError:
				failed++
			}
		}
	}
	return
}

// summaryLine is ` ≡5  ●1  ◐1  ✓2  ○1` (windows, working, waiting
// for you, done and not visited, idle, failed; zero counts hidden) with the
// collapse button ‹ (expand ›) at the right. The rail shows only the
// non-zero working and waiting counts, when they fit.
func (v View) summaryLine(w int, bg string, bx int) string {
	wins, busy, wait, done, idle, failed := v.counts()
	run, runFg := statusGlyph(StatusBusy, v.Spin)
	type item struct {
		glyph, fg string
		n         int
	}
	items := []item{{"≡", Blue, wins}, {run, runFg, busy}, {"◐", Yellow, wait}, {"✓", Teal, done}, {"○", Overlay2, idle}, {"✕", Red, failed}}
	gap := "  "
	if !v.Expanded() {
		items = items[1:3]
		gap = " "
	}
	room := w
	if bx >= 0 {
		room = bx - 1
	}
	segs := []seg{{" ", style{}}}
	used := 1
	for _, it := range items {
		// Zero counts are noise; the window count stays so the line is never empty.
		if it.n == 0 && it.glyph != "≡" {
			continue
		}
		s := it.glyph + strconv.Itoa(it.n)
		sep := ""
		if used > 1 {
			sep = gap
		}
		if used+len(sep)+Width(s) > room {
			if !v.Expanded() {
				segs, used = []seg{{" ", style{}}}, 1 // all or nothing on the rail
			}
			break
		}
		gfg, nfg := it.fg, Subtext0
		if it.n == 0 {
			gfg, nfg = Overlay0, Overlay0
		}
		segs = append(segs, seg{sep, style{}}, seg{it.glyph, style{fg: gfg, bold: it.n > 0}}, seg{strconv.Itoa(it.n), style{fg: nfg}})
		used += len(sep) + Width(s)
	}
	if bx >= 0 {
		btn := "‹"
		if v.Collapsed {
			btn = "›"
		}
		fg := Overlay1
		if v.HoverButton {
			fg = Mauve
		}
		segs = append(segs, seg{repeat(" ", bx-used), style{}}, seg{btn, style{fg: fg, bold: true}})
	}
	return line(w, bg, segs...)
}

// searchLine is the open search (`/  query▏`), or in the expanded view a
// dim `/  search` to click.
func (v View) searchLine(w int, bg string) string {
	if v.Search == nil {
		fg := Overlay0
		if v.HoverSearch {
			fg = Text
		}
		return line(w, bg, seg{"  ", style{}}, seg{"/", style{fg: fg, bold: true}}, seg{"  search", style{fg: fg}})
	}
	q := TruncateLeft(sanitize(string(v.Search.Query)), max(0, w-headerText-1))
	return line(w, bg,
		seg{"  ", style{}},
		seg{"/", style{fg: Mauve, bold: true}},
		seg{"  ", style{}},
		seg{q, style{fg: Text}},
		seg{" ", style{bg: Lavender}})
}

// bar is column 0: the accent ▎ on the active window's header and on
// its current pane's status and branch lines, peach on a drag target,
// else blank. The keyboard cursor is a background, not a bar.
func (v View) bar(row int, on bool) seg {
	const glyph = "▎"
	if v.DragFrom >= 0 && v.DragTo == row && v.DragTo != v.DragFrom {
		return seg{glyph, style{fg: Peach}}
	}
	if on && row >= 0 && row < len(v.Rows) && v.Rows[row].Active {
		return seg{glyph, style{fg: Mauve}}
	}
	return seg{" ", style{}}
}

// numCell is the window number right-aligned in two cells (a longer one
// is kept whole and pushes the line right).
func numCell(n int) string {
	s := strconv.Itoa(n)
	if len(s) < 2 {
		return " " + s
	}
	return s
}

func (v View) cursorOn(row, pane int) bool {
	return v.Cursor != nil && v.Cursor.Row == row && v.Cursor.Pane == pane
}

func (v View) hovered(row, pane int) bool { return v.Hover == row && v.HoverPane == pane }

// header is a window's group header: `▎ 1  name                 ⌁`, the
// name blue, mauve and bold for the active window, brighter on hover.
func (v View) header(i, w int, ctx bool) []seg {
	r := v.Rows[i]
	num, name := style{fg: Overlay1}, style{fg: Blue}
	switch {
	case r.Active:
		num, name = style{fg: Mauve, bold: true}, style{fg: Mauve, bold: true}
	case v.hovered(i, -1) || v.cursorOn(i, -1):
		num, name = style{fg: Text}, style{fg: Sky, bold: true}
	}
	if ctx || v.DragFrom == i {
		name = style{fg: Overlay0}
	}
	n := numCell(r.Index)
	segs := []seg{v.bar(i, true), {n, num}, {"  ", style{}}}
	lead := 1 + Width(n) + 2
	if v.Edit != nil && v.Edit.Row == i && v.Edit.Pane < 0 {
		return append(segs, editSegs(v.Edit, w-lead-rightPad)...)
	}
	mark := ""
	if r.Fallback {
		mark = "⌁"
	}
	nameW := max(0, w-lead-rightPad-Width(mark)-min(1, Width(mark)))
	segs = append(segs, seg{pad(sanitize(r.Name), nameW), name})
	if mark != "" {
		segs = append(segs, seg{" ", style{}}, seg{mark, style{fg: Surface2}})
	}
	return segs
}

// railRow is a window on the collapsed rail: `▎ 1 ● name…`.
func (v View) railRow(i, w int) []seg {
	r := v.Rows[i]
	num, name := style{fg: Overlay1}, style{fg: Subtext1}
	switch {
	case r.Active:
		num, name = style{fg: Mauve, bold: true}, style{fg: Text, bold: true}
	case r.Status == StatusWait || r.Status == StatusDone || r.Status == StatusError:
		name = style{fg: Text}
	case v.hovered(i, -1):
		num, name = style{fg: Text}, style{fg: Text}
	}
	if v.DragFrom == i {
		name = style{fg: Overlay0}
	}
	g, gfg := statusGlyph(r.Status, v.Spin)
	n := numCell(r.Index)
	segs := []seg{v.bar(i, true), {n, num}, {" ", style{}}, {g, style{fg: gfg, bold: r.Status == StatusWait}}, {" ", style{}}}
	lead := 1 + Width(n) + 3
	if v.Edit != nil && v.Edit.Row == i && v.Edit.Pane < 0 {
		return append(segs, editSegs(v.Edit, w-lead)...)
	}
	return append(segs, seg{pad(sanitize(r.Name), max(0, w-lead)), name})
}

// tree is the item's tree column: ├ / └ on its first line, │ below it
// unless it is the window's last item. A single pane has no tree.
func (v View) tree(pc piece, first bool) seg {
	if pc.pane < 0 {
		return seg{"   ", style{}}
	}
	t := "│"
	switch {
	case first && pc.lastItem:
		t = "└"
	case first:
		t = "├"
	case pc.lastItem:
		t = " "
	}
	return seg{"  " + t, style{fg: Surface2}}
}

// onBar reports whether a block line carries the active accent: the
// current pane's status and branch lines.
func (v View) onBar(pc piece) bool {
	r := v.Rows[pc.row]
	return pc.paneIdx < len(r.Panes) && r.Panes[pc.paneIdx].Active && pc.nth < 2
}

// item is an item's status line: `   ├ ● claude: sidebar search   7m5s`.
func (v View) item(pc piece, w int) []seg {
	r := v.Rows[pc.row]
	j := pc.paneIdx
	p := r.Panes[j]
	g, gfg := statusGlyph(p.Status, v.Spin)
	text := p.Name
	if !r.multi() {
		text = p.Label
	}
	nameSt := style{fg: Subtext0}
	switch {
	case v.cursorOn(pc.row, pc.pane) && pc.pane >= 0:
		nameSt = style{fg: Text, bold: true}
	case v.hovered(pc.row, pc.pane) && pc.pane >= 0:
		nameSt = style{fg: Text, bold: true}
	case p.Active && r.Active:
		nameSt = style{fg: Text}
	case p.Claude:
		nameSt = style{fg: Flamingo}
	}
	if ws := v.words(); r.multi() && len(ws) > 0 && !matchWords(ws, p.Name, p.Branch, p.Folder) {
		nameSt = style{fg: Overlay0}
	}
	segs := []seg{v.bar(pc.row, v.onBar(pc)), v.tree(pc, true), {" ", style{}}, {g, style{fg: gfg, bold: p.Status == StatusWait}}, {" ", style{}}}
	if v.Edit != nil && v.Edit.Row == pc.row && v.Edit.Pane == j && pc.pane >= 0 {
		return append(segs, editSegs(v.Edit, w-textCol-rightPad)...)
	}
	el, elFg := "", Overlay0
	if p.Started > 0 && !v.Now.IsZero() {
		running := p.Status == StatusBusy
		el = Elapsed(v.Now.Sub(time.Unix(p.Started, 0)), running)
		if running {
			elFg = Subtext1
		}
	}
	gap := min(1, len(el))
	nameW := max(0, w-textCol-rightPad-Width(el)-gap)
	segs = append(segs, seg{pad(sanitize(text), nameW), nameSt})
	if el != "" {
		segs = append(segs, seg{" ", style{}}, seg{el, style{fg: elFg}})
	}
	return segs
}

// info is a line under an item, in its own colour.
func (v View) info(pc piece) []seg {
	return []seg{v.bar(pc.row, v.onBar(pc)), v.tree(pc, false), {"   ", style{}}, {pc.text, style{fg: pc.fg}}}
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
	if v.Cursor != nil || v.Search != nil || v.Edit != nil {
		out[h-1] = wrap(line(w, bg, v.keyHints(w)...))
		return
	}
	out[h-1] = wrap(line(w, bg, v.footerInfo(w)...))
}

// keyHints replaces the session line while the sidebar has keyboard focus,
// so the keys are discoverable without a help screen. Hints are dropped from
// the right until they fit.
func (v View) keyHints(w int) []seg {
	type hint struct{ key, label string }
	// "/" goes first when room runs out: the search row at the top already shows it.
	hints := []hint{{"j/k", "move"}, {"⏎", "go"}, {"r", "rename"}, {"x", "close"}, {"/", "search"}, {"esc", "back"}}
	switch {
	case v.Edit != nil:
		hints = []hint{{"⏎", "save"}, {"esc", "cancel"}}
	case v.Search != nil:
		hints = []hint{{"↑↓", "move"}, {"⏎", "go"}, {"esc", "clear"}}
	}
	width := func(hs []hint) int {
		n := 1
		for i, h := range hs {
			if i > 0 {
				n += 2
			}
			n += Width(h.key) + 1 + Width(h.label)
		}
		return n + 1
	}
	for len(hints) > 1 && width(hints) > w {
		// Keep "esc" last: it is the way out.
		hints = append(hints[:len(hints)-2], hints[len(hints)-1])
	}
	segs := []seg{{" ", style{}}}
	for i, h := range hints {
		if i > 0 {
			segs = append(segs, seg{"  ", style{}})
		}
		segs = append(segs, seg{h.key, style{fg: Subtext1, bold: true}}, seg{" " + h.label, style{fg: Overlay1}})
	}
	return segs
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
