// Package ui turns sidebar state into terminal lines and parses the
// terminal's input. Everything here is pure except term.go.
package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/search"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/usage"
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
	Fallback bool   // Name came from a fallback namer: dim ⌁ after it
	Naming   bool   // a namer is naming it now (@naming): dim spinner, dim name
	Locked   bool   // the user named it: dim pin after the name, refreshes keep it
}

// Row is one window.
type Row struct {
	ID       string // "@3"
	Index    int
	Name     string
	Active   bool
	Fallback bool      // name came from a fallback namer: dim ⌁
	Naming   bool      // a namer is naming it now (@naming)
	Locked   bool      // the user named it (@name_locked): dim pin
	Status   Status    // the highest of its panes'
	Badge    string    // "attention" | "done" | "": for the flash and the footer
	Panes    []PaneRow // every user pane; a single one is drawn untreed, its own cursor stop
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
	DragFrom      int // row pressed for a drag, -1 when not dragging
	DragFromPane  int // its pane item, -1 a window header
	DragTo        int // row under the pointer, -1 none yet
	DragToPane    int
	Edit          *Edit
	Cursor        *Cursor // nil unless the sidebar has keyboard focus
	Search        *Search // nil unless a search is open
	Flash         string  // badge kind while the rail flashes
	Bg            string  // the sidebar's background ("rrggbb"), "" for the terminal's
	Pinned        bool
	// Scroll is the first content line of the list shown (the list scrolls
	// between the search line and the footer); Layout clamps it.
	Scroll int
	// Compact: one line per window and pane item, no info or spacer lines
	// and no blank lines. Only the user turns it on (c, or ▤).
	Compact      bool
	HoverCompact bool
	NoPreviews   bool // settings: no prompt / reply preview lines
	NoElapsed    bool // settings: no elapsed time on items
	NoBranch     bool // settings: no branch line (a repo pane shows no info line for it)
	// Settings is the open settings menu, nil when closed: it replaces
	// the list.
	Settings      *SettingsMenu
	HoverSettings bool // the ⚙ button
	// The footer's activity glyph: ActRun tasks running (a spinner, with
	// the count when more than one), else ActGlyph, an outcome (✓ · ⌁ ✕).
	ActRun int
	// HintUnlock: R was pressed on a locked row just now: the footer
	// hints lead with "U unlock", emphasised.
	HintUnlock bool
	// Usage: Claude accounts from cswap (SPEC §5c); nil hides the block.
	Usage    []usage.Account
	ActGlyph string
	// Log is the open activity log view, nil when closed: it replaces the
	// list.
	Log *LogView
	// SearchData is the content a search also looks in; nil: names only.
	SearchData *SearchData
}

// LogView is the activity log as drawn: its lines, oldest first, and how
// many lines up from the newest it is scrolled.
type LogView struct {
	Lines []string // "HH:MM glyph text"
	Back  int
}

// SettingsMenu is the settings list as drawn: a label and its value per
// line, and the line under the cursor.
type SettingsMenu struct {
	Labels, Values []string
	Headers        []bool // section headings: dim, no value, not selectable
	Cursor         int
	Hover          int // -1 none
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
	PlusY    int // -1 when scrolled out of view (or a search is open)
	FooterY  int
	CompactX int // the compact toggle's column on the summary line, -1 none
	// The footer's activity glyph: its line and columns, ActY -1 none.
	ActY, ActFrom, ActTo int
	SettingsX            int // the ⚙ button's column on the summary line, -1 none

	// The list: content lines (the whole layout, scrolled or not) shown in
	// ListH lines from ListTop, from content line Scroll on.
	ListTop, ListH int
	Scroll         int
	MaxScroll      int
	UpY, DownY     int      // the ▲ / ▼ indicator lines, -1 when not drawn
	UpN, DownN     int      // windows hidden above / below
	Content        []Placed // every content line, Y in content space
	PlusLine       int      // content line of "+", -1 none

	pieces  []piece // for Lines
	cpieces []piece // for Content
}

// Placed is one content line and what it belongs to.
type Placed struct {
	Y     int
	Hit   Hit
	Start bool // the first line of its block: a header, or an item's first line
}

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

// piece is one drawable line of a window block.
type piece struct {
	kind     int // pieceHeader, pieceItem, pieceInfo, pieceSpacer
	row      int
	pane     int // -1 for the header, spacerPane for a spacer
	text     string
	fg       string
	lastItem bool        // the window's last item: └, and no │ under it
	nth      int         // line of its item: 0 the status line, 1 the next...
	paneIdx  int         // the pane drawn
	snip     *search.Hit // a search snippet line: highlight its matches
}

const (
	pieceHeader = iota
	pieceItem
	pieceInfo
	pieceSpacer  // the small gap between two pane items: only the tree's │
	pieceSetting // a line of the settings menu
	pieceLog     // a line of the activity log view
)

// CompactGlyph is the compact toggle on the summary line: ▤, one cell in
// tmux (☰ U+2630 is two there, and pushed the collapse button off the
// line).
const CompactGlyph = "▤"

// SettingsGlyph opens the settings menu: ⚙ without a variation selector,
// one cell in tmux (measured with cursor_x on tmux 3.8).
const SettingsGlyph = "⚙"

// spacerPane is a spacer's pane: no pane's, so a pane cursor or hover
// never covers it, while a window cursor does.
const spacerPane = -2

// infoLines are the lines under an item: `<BranchMark> branch` (or the folder),
// what it waits for (or why it failed), and two lines at most of its last
// prompt or of Claude's reply (`▷ …`); an idle Claude with neither says
// it is waiting for a prompt.
func (v View) infoLines(p PaneRow, w int) []piece {
	tw := max(0, w-textCol-rightPad)
	var out []piece
	switch {
	case p.Branch != "":
		if !v.NoBranch {
			out = append(out, piece{text: Truncate(BranchMark+" "+sanitize(p.Branch), tw), fg: Teal})
		}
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
	if v.NoPreviews {
		pr = ""
	}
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
func (v View) block(i int, f filtered) []piece {
	r := v.Rows[i]
	out := []piece{{kind: pieceHeader, row: i, pane: -1}}
	if !v.Expanded() {
		return out
	}
	w := v.inner()
	shown := f.panes[i]
	for k, j := range shown {
		p := r.Panes[j]
		last := k == len(shown)-1
		owner := j // a single pane's lines are its own too: a cursor stop of their own
		var lines []piece
		if k > 0 && r.multi() && !v.Compact {
			out = append(out, piece{kind: pieceSpacer, row: i, pane: spacerPane, paneIdx: -1})
		}
		if r.multi() || p.Name != "" || p.Label != "" || p.Status != StatusNone {
			lines = append(lines, piece{kind: pieceItem}) // a lone pane's line carries its name
		}

		var hit *search.Hit
		if v.query() != "" {
			hit = f.paneHit[i][j]
		}
		if !v.Compact {
			if hit != nil && hit.Glyph != "" {
				// A content hit: its snippet in place of the prompt preview.
				q := p
				q.Prompt, q.Response = "", false
				lines = append(lines, v.infoLines(q, w)...)
				sn := snippetLine(hit, w)
				sn.nth = len(lines) + 1
				lines = append(lines, sn)
			} else {
				lines = append(lines, v.infoLines(p, w)...)
			}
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

// Layout computes the geometry. The summary line and the search line stay
// at the top and the footer at the bottom; between them the list scrolls:
// window blocks (a header, then an item per pane with its info lines, a
// spacer line between items), a blank line between blocks and before "+".
// Compact drops the info, spacer and blank lines. Nothing is dropped to
// make room: what does not fit is scrolled to, and ▲ / ▼ on the first and
// last list lines say how many windows are out of view.
func Layout(v View) Geometry {
	g := Geometry{Width: v.Width, Height: v.Height, SummaryY: -1, SearchY: -1, PlusY: -1, ButtonX: -1, CompactX: -1, SettingsX: -1, UpY: -1, DownY: -1, PlusLine: -1}
	g.FooterY = max(0, v.Height-footerLines-len(v.usageLines()))
	g.ActY = -1
	if from, to := v.ActivityX(); from >= 0 && v.Height >= footerLines {
		g.ActY, g.ActFrom, g.ActTo = v.Height-1, from, to
	}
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
		if v.Expanded() {
			// Left to right: compact, settings, collapse.
			g.SettingsX = g.ButtonX - 2
			g.CompactX = g.SettingsX - 2
		}
	}
	if v.Settings != nil && v.Expanded() {
		return v.settingsLayout(g)
	}
	if v.Log != nil && v.Expanded() {
		return v.logLayout(g)
	}
	airy := !v.Compact
	plus := v.Search == nil
	cy := 0
	add := func(pc piece) {
		h := RowHit(pc.row)
		switch {
		case pc.kind == pieceSpacer:
			h = Hit{} // a gap, like a blank line
		case pc.pane >= 0:
			h = PaneHit(pc.row, pc.pane)
		}
		start := pc.kind == pieceHeader || pc.kind == pieceItem
		if pc.kind == pieceInfo && pc.pane >= 0 && len(g.Content) > 0 && g.Content[len(g.Content)-1].Hit != h {
			start = true
		}
		g.Content = append(g.Content, Placed{Y: cy, Hit: h, Start: start})
		g.cpieces = append(g.cpieces, pc)
		cy++
	}
	// The rail: the summary, one blank line, a window per line with no
	// blank lines between, a blank line, "+". Expanded: a blank line
	// under the search line and between windows, unless compact.
	rail := !v.Expanded()
	if rail || airy {
		cy++
	}
	for k, i := range f.wins {
		if k > 0 && airy && !rail {
			cy++
		}
		for _, pc := range v.block(i, f) {
			add(pc)
		}
	}
	if plus {
		if len(f.wins) > 0 && (airy || rail) {
			cy++
		}
		g.PlusLine = cy
		cy++
	}
	g.ListTop = min(top, g.FooterY)
	g.ListH = max(0, g.FooterY-g.ListTop)
	g.MaxScroll = max(0, cy-g.ListH)
	g.Scroll = min(max(v.Scroll, 0), g.MaxScroll)
	first, last := g.Scroll, g.Scroll+g.ListH-1 // content lines shown
	if g.ListH >= 3 {
		if g.Scroll > 0 {
			g.UpY = g.ListTop
			first++
		}
		if g.Scroll < g.MaxScroll {
			g.DownY = g.ListTop + g.ListH - 1
			last--
		}
	}
	for k, l := range g.Content {
		pc := g.cpieces[k]
		if pc.kind == pieceHeader {
			if l.Y < first {
				g.UpN++
			} else if l.Y > last {
				g.DownN++
			}
		}
		if l.Y < first || l.Y > last {
			continue
		}
		g.Lines = append(g.Lines, Placed{Y: g.ListTop + l.Y - g.Scroll, Hit: l.Hit, Start: l.Start})
		g.pieces = append(g.pieces, pc)
	}
	if g.PlusLine >= first && g.PlusLine <= last {
		g.PlusY = g.ListTop + g.PlusLine - g.Scroll
	}
	return g
}

// settingsLayout puts the settings menu in place of the search line and
// the list: a title, a blank line, one line per setting, scrolled so the
// cursor shows.
func (v View) settingsLayout(g Geometry) Geometry {
	g.SearchY = -1
	g.ListTop = min(1, g.FooterY)
	g.ListH = max(0, g.FooterY-g.ListTop)
	n := len(v.Settings.Labels)
	g.MaxScroll = max(0, 2+n-g.ListH)
	g.Scroll = min(max(0, 2+v.Settings.Cursor+2-g.ListH), g.MaxScroll)
	for i := 0; i < n; i++ {
		y := g.ListTop + 2 + i - g.Scroll
		if y < g.ListTop || y >= g.FooterY {
			continue
		}
		g.Lines = append(g.Lines, Placed{Y: y, Hit: Hit{HitSetting, i, -1}, Start: true})
		g.pieces = append(g.pieces, piece{kind: pieceSetting, row: i, pane: -1})
	}
	return g
}

// logLayout shows the activity log in place of the search line and the
// list: a title, then the lines, the newest at the bottom.
func (v View) logLayout(g Geometry) Geometry {
	g.SearchY = -1
	g.ListTop = min(1, g.FooterY)
	g.ListH = max(0, g.FooterY-g.ListTop-1) // the title line
	n := len(v.Log.Lines)
	g.MaxScroll = max(0, n-g.ListH)
	back := min(max(v.Log.Back, 0), g.MaxScroll)
	g.Scroll = g.MaxScroll - back // first line shown
	for k := 0; k < g.ListH && g.Scroll+k < n; k++ {
		i := g.Scroll + k
		g.Lines = append(g.Lines, Placed{Y: g.ListTop + 1 + k, Hit: Hit{}, Start: true})
		g.pieces = append(g.pieces, piece{kind: pieceLog, row: i, pane: -1})
	}
	return g
}

// logLine is one activity log line: the time dim, the glyph in its
// colour, the text.
func (v View) logLine(i, w int) []seg {
	at, glyph, text := splitLog(v.Log.Lines[i])
	tw := max(0, w-1-Width(at)-1-Width(glyph)-1-rightPad)
	return []seg{{" ", style{}}, {at, style{fg: Overlay0}}, {" ", style{}}, {glyph, style{fg: GlyphColor(glyph), bold: true}},
		{" ", style{}}, {Truncate(sanitize(text), tw), style{fg: Subtext1}}}
}

func splitLog(l string) (at, glyph, text string) {
	f := strings.SplitN(l, " ", 3)
	switch len(f) {
	case 3:
		return f[0], f[1], f[2]
	case 2:
		return f[0], f[1], ""
	}
	return "", "", l
}

// GlyphColor is an activity glyph's colour.
func GlyphColor(g string) string {
	switch g {
	case "✓":
		return Green
	case "⌁":
		return Yellow
	case "✕":
		return Red
	case "!":
		return Peach
	}
	return Overlay0
}

// Spinner is the activity spinner's frame for spin.
func Spinner(spin int) string {
	const frames = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"
	r := []rune(frames)
	return string(r[(spin%len(r)+len(r))%len(r)])
}

// settingLine is one line of the settings menu: the label, and the value
// right-aligned.
func (v View) settingLine(i, w int) []seg {
	m := v.Settings
	if i < len(m.Headers) && m.Headers[i] {
		return []seg{{" ", style{}}, {Truncate(sanitize(m.Labels[i]), max(0, w-1-rightPad)), style{fg: Overlay1, bold: true}}}
	}
	lab, val := sanitize(m.Labels[i]), sanitize(m.Values[i])
	lst, vst := style{fg: Subtext0}, style{fg: Blue}
	switch {
	case i == m.Cursor:
		lst, vst = style{fg: Text, bold: true}, style{fg: Mauve, bold: true}
	case i == m.Hover:
		lst = style{fg: Text}
	}
	if val == "off" {
		vst.fg = Overlay0
	}
	vw := Width(val)
	lw := max(0, w-3-vw-1-rightPad)
	return []seg{{"   ", style{}}, {pad(Truncate(lab, lw), lw), lst}, {" ", style{}}, {val, vst}}
}

// Page is how far a full page scrolls: the list less two lines, so the
// last lines of one page stay in view on the next.
func (g Geometry) Page() int { return max(1, g.ListH-2) }

// ContentY is the content line of h's first line (a window's header, a
// pane's item), -1 when it is not laid out.
func (g Geometry) ContentY(h Hit) int {
	for _, l := range g.Content {
		if l.Start && l.Hit == h {
			return l.Y
		}
	}
	return -1
}

// ScrollToShow is the scroll that shows content line y with off lines of
// context above and below (vim's scrolloff), moving as little as possible
// from the current scroll; the indicator lines do not count as shown.
func (g Geometry) ScrollToShow(y, off int) int {
	sc := g.Scroll
	if y < 0 || g.ListH <= 0 {
		return sc
	}
	n := len(g.Content)
	if g.PlusLine >= 0 {
		n = max(n, g.PlusLine+1)
	}
	for i := 0; i < 3; i++ { // the indicators come and go as it moves
		lo, hi := sc, sc+g.ListH-1
		if g.ListH >= 3 && sc > 0 {
			lo++
		}
		if g.ListH >= 3 && sc < g.MaxScroll {
			hi--
		}
		want0, want1 := max(0, y-off), y+off
		switch {
		case want0 < lo:
			sc -= lo - want0
		case want1 > hi && want0 > lo:
			sc += min(want1-hi, want0-lo)
		}
		sc = min(max(sc, 0), g.MaxScroll)
	}
	return sc
}

const footerLines = 2 // separator + session line

// HitKind says what a click landed on.
type HitKind int

const (
	HitNone HitKind = iota
	HitRow          // a window's lines, or a pane's item (Pane >= 0)
	HitPlus
	HitSearch
	HitButton   // the collapse / expand button
	HitCompact  // the compact toggle
	HitUp       // the ▲ indicator: a page up
	HitDown     // the ▼ indicator: a page down
	HitSettings // the ⚙ button
	HitSetting  // a line of the settings menu (Row: its index)
	HitActivity // the footer's activity glyph: opens the log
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
	if g.SummaryY >= 0 && y == g.SummaryY && g.ButtonX >= 0 && x >= g.ButtonX && x <= g.ButtonX+1 {
		return Hit{HitButton, -1, -1}
	}
	if g.SummaryY >= 0 && y == g.SummaryY && g.CompactX >= 0 && x >= g.CompactX-1 && x <= g.CompactX {
		return Hit{HitCompact, -1, -1}
	}
	if g.SummaryY >= 0 && y == g.SummaryY && g.SettingsX >= 0 && x >= g.SettingsX-1 && x <= g.SettingsX {
		return Hit{HitSettings, -1, -1}
	}
	if g.UpY >= 0 && y == g.UpY {
		return Hit{HitUp, -1, -1}
	}
	if g.ActY >= 0 && y == g.ActY && x >= g.ActFrom && x <= g.ActTo {
		return Hit{HitActivity, -1, -1}
	}
	if g.DownY >= 0 && y == g.DownY {
		return Hit{HitDown, -1, -1}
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
	for k, l := range g.Content {
		pc := g.cpieces[k]
		switch {
		case pc.kind == pieceHeader && f.winMatch[pc.row]:
			out = append(out, l.Hit)
		case l.Start && l.Hit.IsPane() && f.paneMatch[pc.row][pc.pane]:
			out = append(out, l.Hit)
		}
	}
	return out
}

// baseBg is the sidebar's background: Bg (the terminal's own, a shade
// darker), or none when the terminal did not say; a window's flash tints it.
func (v View) baseBg() string {
	switch v.Flash {
	case "done":
		return flashDoneBg
	case "attention":
		return flashAttnBg
	}
	return v.Bg
}

// SidebarShade is how much darker the sidebar is than the terminal.
const SidebarShade = 0.8

// Darken scales a "rrggbb" colour by f (0..1): the sidebar's background
// from the terminal's. "" stays "".
func Darken(hex string, f float64) string {
	if len(hex) != 6 {
		return ""
	}
	r, g, b := rgb(hex)
	d := func(c int) int { return int(float64(c)*f + 0.5) }
	return fmt.Sprintf("%02x%02x%02x", d(r), d(g), d(b))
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
		out[g.SummaryY] = wrap(v.summaryLine(w, bg, g.ButtonX, g.CompactX))
	}
	if g.SearchY >= 0 {
		out[g.SearchY] = wrap(v.searchLine(w, bg))
	}
	if v.Settings != nil && v.Expanded() && g.Scroll < 1 && g.ListTop < g.FooterY {
		out[g.ListTop] = wrap(line(w, bg, seg{"  " + SettingsGlyph + "  ", style{fg: Overlay1}}, seg{"settings", style{fg: Blue, bold: true}}))
	}
	if v.Log != nil && v.Settings == nil && v.Expanded() && g.ListTop < g.FooterY {
		title := "activity log"
		if len(v.Log.Lines) == 0 {
			title = "activity log: empty"
		}
		out[g.ListTop] = wrap(line(w, bg, seg{"  ≣  ", style{fg: Overlay1}}, seg{title, style{fg: Blue, bold: true}}))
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
		case pieceSpacer:
			segs = []seg{v.bar(pc.row, pc.pane, false), {"  │", style{fg: Surface2}}}
		case pieceSetting:
			segs = v.settingLine(pc.row, w)
		case pieceLog:
			segs = v.logLine(pc.row, w)
		}
		lbg := bg
		if v.cursorBlock(pc) {
			lbg = Surface0
		}
		out[l.Y] = wrap(line(w, lbg, segs...))
	}
	for _, ind := range []struct {
		y, n  int
		glyph string
	}{{g.UpY, g.UpN, "▲"}, {g.DownY, g.DownN, "▼"}} {
		if ind.y < 0 {
			continue
		}
		t := ind.glyph
		if v.Expanded() && ind.n > 0 {
			t += " " + strconv.Itoa(ind.n) + " more"
		}
		out[ind.y] = wrap(line(w, bg, seg{repeat(" ", headerText-1) + t, style{fg: Overlay0}}))
	}
	if g.PlusY >= 0 {
		fg := Overlay0
		if v.HoverPlus {
			fg = Green
		}
		// The rail: `+ new`; expanded: `+  new window`, its label in
		// the header title column.
		label, gap := "new", " "
		if v.Expanded() {
			label, gap = "new window", "  "
		}
		out[g.PlusY] = wrap(line(w, bg,
			seg{"  ", style{}},
			seg{"+", style{fg: fg, bold: true}},
			seg{gap + label, style{fg: fg}}))
	}
	if v.Search != nil && v.Settings == nil && len(Nav(v)) == 0 {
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
	if pc.kind == pieceSetting {
		return pc.row == v.Settings.Cursor
	}
	if pc.kind == pieceLog {
		return false
	}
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
func (v View) summaryLine(w int, bg string, bx, cx int) string {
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
	}
	room := w
	if bx >= 0 {
		room = bx - 1
	}
	if cx >= 0 {
		room = cx - 1
	}
	segs := []seg{{" ", style{}}}
	used := 1
	for _, it := range items {
		// Zero counts are noise; the window count stays so the line is never empty.
		if it.n == 0 && it.glyph != "≡" {
			continue
		}
		s := it.glyph + " " + strconv.Itoa(it.n)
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
		segs = append(segs, seg{sep, style{}}, seg{it.glyph, style{fg: gfg, bold: it.n > 0}}, seg{" " + strconv.Itoa(it.n), style{fg: nfg}})
		used += len(sep) + Width(s)
	}
	if cx >= 0 {
		// Compact (dim off, mauve on), then settings, then collapse.
		cfg, sfg := Overlay0, Overlay0
		switch {
		case v.HoverCompact:
			cfg = Sky
		case v.Compact:
			cfg = Mauve
		}
		switch {
		case v.HoverSettings:
			sfg = Sky
		case v.Settings != nil:
			sfg = Mauve
		}
		segs = append(segs, seg{repeat(" ", cx-used), style{}}, seg{CompactGlyph, style{fg: cfg, bold: v.Compact}},
			seg{" ", style{}}, seg{SettingsGlyph, style{fg: sfg, bold: v.Settings != nil}})
		used = cx + 3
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

// bar is column 0 of a line of row (pane -1: the header): the accent ▎
// on the active window's header and on its current pane's status and
// branch lines, peach on a drop target, else blank. The keyboard cursor is
// a background, not a bar.
func (v View) bar(row, pane int, on bool) seg {
	const glyph = "▎"
	if v.dropOn(row, pane) {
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
	switch {
	case v.dropOn(i, -1):
		num, name = style{fg: Peach, bold: true}, style{fg: Peach, bold: true}
	case ctx || v.dragSource(i, -1):
		name = style{fg: Overlay0}
	}
	n := numCell(r.Index)
	// `▎ N title`: one space between number and title (two read as a
	// gap); no reserved glyph column, headers have no status glyph.
	segs := []seg{v.bar(i, -1, true), {n, num}, {" ", style{}}}
	lead := 1 + Width(n) + 1
	if v.Edit != nil && v.Edit.Row == i && v.Edit.Pane < 0 {
		return append(segs, editSegs(v.Edit, w-lead-rightPad)...)
	}
	mark := ""
	switch {
	case r.Fallback:
		mark = "⌁"
	case r.Locked:
		mark = PinMark
	}
	if r.Naming {
		// Being named: a dim spinner where ⌁ goes, the name dim.
		mark, name = Spinner(v.Spin), style{fg: Overlay0}
	}
	nameW := max(0, w-lead-rightPad-Width(mark)-min(1, Width(mark)))
	var pos []int
	if v.query() != "" {
		if h := v.filter().winHit[i]; h != nil {
			pos = h.NamePos[0]
		}
	}
	segs = append(segs, hlSegs(r.Name, pos, nameW, name)...)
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
	switch {
	case v.dropOn(i, -1):
		num, name = style{fg: Peach, bold: true}, style{fg: Peach, bold: true}
	case v.dragSource(i, -1):
		name = style{fg: Overlay0}
	}
	g, gfg := statusGlyph(r.Status, v.Spin)
	n := numCell(r.Index)
	segs := []seg{v.bar(i, -1, true), {n, num}, {" ", style{}}, {g, style{fg: gfg, bold: r.Status == StatusWait}}, {" ", style{}}}
	lead := 1 + Width(n) + 3
	if v.Edit != nil && v.Edit.Row == i && v.Edit.Pane < 0 {
		return append(segs, editSegs(v.Edit, w-lead)...)
	}
	return append(segs, seg{pad(sanitize(r.Name), max(0, w-lead)), name})
}

// tree is the item's tree column: ├ / └ on its first line, │ below it
// unless it is the window's last item. A single pane has no tree.
func (v View) tree(pc piece, first bool) seg {
	if pc.pane < 0 || !v.Rows[pc.row].multi() {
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
	if text == "" {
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
	switch {
	case v.dropOn(pc.row, pc.pane) && pc.pane >= 0 && v.DragTo == v.DragFrom:
		nameSt = style{fg: Peach, bold: true} // the pane a swap lands on
	case v.dragSource(pc.row, pc.pane) && pc.pane >= 0:
		nameSt = style{fg: Overlay0}
	}
	segs := []seg{v.bar(pc.row, pc.pane, v.onBar(pc)), v.tree(pc, true), {" ", style{}}, {g, style{fg: gfg, bold: p.Status == StatusWait}}, {" ", style{}}}
	if v.Edit != nil && v.Edit.Row == pc.row && v.Edit.Pane == j && pc.pane >= 0 {
		return append(segs, editSegs(v.Edit, w-textCol-rightPad)...)
	}
	el, elFg := "", Overlay0
	if p.Started > 0 && !v.Now.IsZero() && !v.NoElapsed {
		running := p.Status == StatusBusy
		el = Elapsed(v.Now.Sub(time.Unix(p.Started, 0)), running)
		if running {
			elFg = Subtext1
		}
	}
	mark := ""
	switch {
	case p.Fallback:
		mark = "⌁"
	case p.Locked:
		mark = PinMark
	}
	if p.Naming {
		// Being named: a dim spinner in the status column, or after the
		// name when a status glyph holds the column; the name dims.
		nameSt = style{fg: Overlay0}
		if p.Status == StatusNone {
			segs[3] = seg{Spinner(v.Spin), style{fg: Overlay0}}
		} else {
			mark = Spinner(v.Spin)
		}
	}
	gap := min(1, len(el)) + min(1, len(mark))
	nameW := max(0, w-textCol-rightPad-Width(el)-Width(mark)-gap)
	var pos []int
	if v.query() != "" {
		if h := v.filter().paneHit[pc.row][j]; h != nil {
			field := 0 // the pane's name
			if !r.multi() {
				field = 3 // a lone pane's name (the window's fields come first)
			}
			pos = h.NamePos[field]
		}
	}
	segs = append(segs, hlSegs(text, pos, nameW, nameSt)...)
	if mark != "" {
		segs = append(segs, seg{" ", style{}}, seg{mark, style{fg: Surface2}})
	}
	if el != "" {
		segs = append(segs, seg{" ", style{}}, seg{el, style{fg: elFg}})
	}
	return segs
}

// info is a line under an item, in its own colour.
func (v View) info(pc piece) []seg {
	segs := []seg{v.bar(pc.row, pc.pane, v.onBar(pc)), v.tree(pc, false), {"   ", style{}}}
	if h := pc.snip; h != nil {
		// glyph, space, the line cut around its first match
		tw := max(0, v.inner()-textCol-rightPad-2)
		line := search.CleanCached(h.Glyph, h.Snippet)
		pos := h.SnipPos
		if line != strings.Join(strings.Fields(h.Snippet), " ") {
			pos = nil // redaction moved the text: no highlight
		}
		snip, sp := fuzzySnippet(line, pos, tw)
		segs = append(segs, seg{h.Glyph + " ", style{fg: Overlay1}})
		return append(segs, hlSegs(snip, sp, tw, style{fg: Overlay0})...)
	}
	return append(segs, seg{pc.text, style{fg: pc.fg}})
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
	ul := v.usageLines()
	for i, l := range ul {
		out[h-2-len(ul)+i] = wrap(line(w, bg, l...))
	}
	if v.dragging() && v.DragTo >= 0 {
		out[h-1] = wrap(line(w, bg, v.dragHint(w)...))
		return
	}
	if v.Cursor != nil || v.Search != nil || v.Edit != nil || v.Settings != nil || v.Log != nil {
		// The activity glyph keeps its place at the right end.
		if a, ok := v.actSeg(); ok && w > Width(a.text)+4 {
			aw := Width(a.text)
			hints := v.keyHints(w - aw - 1)
			out[h-1] = wrap(line(w, bg, append(append(hints, seg{repeat(" ", max(0, w-aw-1-segsWidth(hints))), style{}}), a, seg{" ", style{}})...))
			return
		}
		out[h-1] = wrap(line(w, bg, v.keyHints(w)...))
		return
	}
	out[h-1] = wrap(line(w, bg, v.footerInfo(w)...))
}

// Drop is what releasing a drag does: a window header moves to another
// window's place; a pane line swaps with another pane of its window, or
// joins another window.
type Drop int

const (
	DropNone Drop = iota
	DropMove
	DropSwap
	DropJoin
)

func (v View) dragging() bool { return v.DragFrom >= 0 && v.DragFrom < len(v.Rows) }

// dragSource: row/pane is the item being dragged.
func (v View) dragSource(row, pane int) bool {
	return v.dragging() && v.DragTo >= 0 && row == v.DragFrom && pane == v.DragFromPane
}

// DropTarget is the drop under the pointer: the row, and the pane for a
// swap (-1: the whole window).
func (v View) DropTarget() (row, pane int, d Drop) {
	if !v.dragging() || v.DragTo < 0 || v.DragTo >= len(v.Rows) {
		return -1, -1, DropNone
	}
	switch {
	case v.DragFromPane < 0 && v.DragTo != v.DragFrom:
		return v.DragTo, -1, DropMove
	case v.DragFromPane < 0:
	case v.DragTo != v.DragFrom:
		return v.DragTo, -1, DropJoin
	case v.DragToPane >= 0 && v.DragToPane != v.DragFromPane:
		return v.DragTo, v.DragToPane, DropSwap
	}
	return -1, -1, DropNone
}

// dropOn: a line of row/pane is part of the drop target (every line of a
// target window, only the target pane's for a swap).
func (v View) dropOn(row, pane int) bool {
	r, p, d := v.DropTarget()
	return d != DropNone && r == row && (p < 0 || p == pane)
}

// dragHint is the footer while dragging: what the release will do.
func (v View) dragHint(w int) []seg {
	r, p, d := v.DropTarget()
	glyph, text := "⇅", "drag onto a window"
	if v.DragFromPane >= 0 {
		glyph, text = "⇄", "drag onto a pane or window"
	}
	switch d {
	case DropMove:
		text = fmt.Sprintf("move to %d %s", v.Rows[r].Index, v.Rows[r].Name)
	case DropJoin:
		glyph, text = "→", fmt.Sprintf("join %d %s", v.Rows[r].Index, v.Rows[r].Name)
	case DropSwap:
		pr := v.Rows[r].Panes[p]
		name := pr.Name
		if name == "" {
			name = pr.Label
		}
		text = "swap with " + name
	}
	st := style{fg: Overlay1}
	if d != DropNone {
		st = style{fg: Peach, bold: true}
	}
	return []seg{{" " + glyph + " ", style{fg: Peach, bold: true}}, {pad(sanitize(text), max(0, w-4)), st}}
}

// actSeg is the footer's activity glyph: the spinner (with the count of
// running tasks above one), else the last outcome.
func (v View) actSeg() (seg, bool) {
	switch {
	case v.ActRun > 1:
		return seg{Spinner(v.Spin) + " " + strconv.Itoa(v.ActRun), style{fg: Peach}}, true // SPEC §0
	case v.ActRun == 1:
		return seg{Spinner(v.Spin), style{fg: Peach}}, true
	case v.ActGlyph != "":
		return seg{v.ActGlyph, style{fg: GlyphColor(v.ActGlyph), bold: v.ActGlyph != "·"}}, true
	}
	return seg{}, false
}

func segsWidth(ss []seg) int {
	n := 0
	for _, s := range ss {
		n += Width(s.text)
	}
	return n
}

// ActivityX is the footer column range of the activity glyph, -1 when
// none: the footer is drawn with it, a click there opens the log.
func (v View) ActivityX() (from, to int) {
	a, ok := v.actSeg()
	if !ok || v.Height < 1 {
		return -1, -1
	}
	w := v.inner()
	var segs []seg
	if v.Cursor != nil || v.Search != nil || v.Edit != nil || v.Settings != nil || v.Log != nil {
		aw := Width(a.text)
		return w - aw - 1, w - 2
	}
	segs = v.footerInfo(w)
	x := 0
	for _, s := range segs {
		if s.text == a.text && s.st == a.st {
			return x, x + Width(s.text) - 1
		}
		x += Width(s.text)
	}
	return -1, -1
}

// keyHints replaces the session line while the sidebar has keyboard focus,
// so the keys are discoverable without a help screen. Hints are dropped from
// the right until they fit.
func (v View) keyHints(w int) []seg {
	type hint struct{ key, label string }
	// "/" goes first when room runs out: the search row at the top already shows it.
	hints := []hint{{"j/k", "move"}, {"⏎", "go"}, {"r", "rename"}, {"x", "close"}, {"c", "compact"}, {"s", "settings"}, {"R", "refresh"}, {"U", "unlock"}, {"L", "log"}, {"/", "search"}, {"esc", "back"}}
	switch {
	case v.Settings != nil:
		hints = []hint{{"j/k", "move"}, {"⏎", "change"}, {"h/l", "cycle"}, {"esc", "close"}}
	case v.Log != nil:
		hints = []hint{{"j/k", "scroll"}, {"G", "newest"}, {"esc", "close"}}
	case v.Edit != nil:
		hints = []hint{{"⏎", "save"}, {"esc", "cancel"}}
	case v.Search != nil:
		hints = []hint{{"↑↓", "move"}, {"⏎", "go"}, {"tab", "next hit"}, {"esc", "clear"}}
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
	if v.HintUnlock && v.Settings == nil && v.Log == nil && v.Edit == nil && v.Search == nil {
		// R on a locked row: the way to unlock comes first, so it shows.
		hints = []hint{{"U", "unlock"}, {"R", "refresh"}, {"esc", "back"}}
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
		key, label := style{fg: Subtext1, bold: true}, style{fg: Overlay1}
		if v.HintUnlock && h.key == "U" {
			key, label = style{fg: Yellow, bold: true}, style{fg: Yellow}
		}
		segs = append(segs, seg{h.key, key}, seg{" " + h.label, label})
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
	if a, ok := v.actSeg(); ok {
		items = append(items, a)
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
