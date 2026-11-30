package ui

import (
	"sort"
	"strconv"
	"strings"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/fuzzy"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/search"
)

// SearchData is what the sidebar knows beyond the rows for a content
// search: each pane's searchable content (by pane id), each window's
// description and keywords (by window id), and which of a pane's hits Tab
// picked. Ver changes when any of it, or the rows, change.
type SearchData struct {
	Panes map[string]*search.Pane
	Wins  map[string]*search.Pane
	Pick  map[string]int
	Ver   int

	cacheKey string
	cache    *filtered
}

// filtered is what the search leaves on screen, in rank order. Without a
// search (or an empty query) everything is shown in tmux's order and
// everything matches.
type filtered struct {
	wins      []int   // rows shown, in order
	panes     [][]int // per row: items shown, in order
	winMatch  []bool  // per row: the window itself matches (a cursor stop)
	paneMatch [][]bool
	winHit    []*search.Hit
	paneHit   [][]*search.Hit
}

func (v View) query() string {
	if v.Search == nil {
		return ""
	}
	return strings.TrimSpace(string(v.Search.Query))
}

func (v View) filter() filtered {
	q := v.query()
	d := v.SearchData
	key := ""
	if d != nil {
		key = q + "\x00" + strconv.Itoa(d.Ver) + "\x00" + strconv.Itoa(len(v.Rows))
		if d.cache != nil && d.cacheKey == key {
			return *d.cache
		}
	}
	f := v.filterNow(q)
	if d != nil {
		d.cacheKey, d.cache = key, &f
	}
	return f
}

func (v View) content(id string, wins bool) *search.Pane {
	if v.SearchData == nil {
		return nil
	}
	m := v.SearchData.Panes
	if wins {
		m = v.SearchData.Wins
	}
	return m[id]
}

// pick applies Tab: the k-th content hit of a pane instead of its best.
func (v View) pick(id string, h *search.Hit) {
	if v.SearchData == nil || h == nil || len(h.Alts) == 0 {
		return
	}
	if k := v.SearchData.Pick[id]; k > 0 {
		a := h.Alts[k%len(h.Alts)]
		h.Glyph, h.Snippet, h.SnipPos = a.Glyph, a.Line, a.Pos
	}
}

// SearchHit is what the open search shows for a row's window (pane -1)
// or one of its panes: its best hit, or the one Tab picked; nil when the
// item does not match or no query is typed.
func (v View) SearchHit(row, pane int) *search.Hit {
	if v.query() == "" || row < 0 || row >= len(v.Rows) {
		return nil
	}
	f := v.filter()
	if pane < 0 {
		return f.winHit[row]
	}
	if pane >= len(f.paneHit[row]) {
		return nil
	}
	return f.paneHit[row][pane]
}

func merge(ps ...*search.Pane) search.Pane {
	var m search.Pane
	for _, p := range ps {
		if p == nil {
			continue
		}
		m.Desc = strings.TrimSpace(m.Desc + " " + p.Desc)
		m.Keywords = strings.TrimSpace(m.Keywords + " " + p.Keywords)
		m.Commands = append(m.Commands, p.Commands...)
		m.Transcript = append(m.Transcript, p.Transcript...)
		m.Scrollback = append(m.Scrollback, p.Scrollback...)
	}
	return m
}

func (v View) filterNow(q string) filtered {
	n := len(v.Rows)
	f := filtered{panes: make([][]int, n), winMatch: make([]bool, n), paneMatch: make([][]bool, n),
		winHit: make([]*search.Hit, n), paneHit: make([][]*search.Hit, n)}
	terms := fuzzy.Parse(q)
	best := make([]int, n)
	for i, r := range v.Rows {
		f.paneMatch[i] = make([]bool, len(r.Panes))
		f.paneHit[i] = make([]*search.Hit, len(r.Panes))
		if len(terms) == 0 {
			f.winMatch[i] = true
			for j := range r.Panes {
				f.paneMatch[i][j] = true
				f.panes[i] = append(f.panes[i], j)
			}
			if !r.multi() && len(r.Panes) != 1 {
				f.panes[i] = nil
			}
			f.wins = append(f.wins, i)
			continue
		}
		if r.multi() {
			wc := v.content(r.ID, true)
			var wp search.Pane
			if wc != nil {
				wp = search.Pane{Desc: wc.Desc, Keywords: wc.Keywords}
			}
			if h, ok := search.Score([]string{r.Name}, wp, terms); ok {
				f.winMatch[i], f.winHit[i], best[i] = true, &h, h.Score
			}
			for j, p := range r.Panes {
				pc := v.content(p.ID, false)
				var c search.Pane
				if pc != nil {
					c = *pc
				}
				if h, ok := search.Score([]string{p.Name, p.Branch, p.Folder}, c, terms); ok {
					v.pick(p.ID, &h)
					f.paneMatch[i][j], f.paneHit[i][j] = true, &h
					f.panes[i] = append(f.panes[i], j)
					best[i] = max(best[i], h.Score)
				}
			}
			sort.SliceStable(f.panes[i], func(a, b int) bool {
				return f.paneHit[i][f.panes[i][a]].Score > f.paneHit[i][f.panes[i][b]].Score
			})
		} else {
			names := []string{r.Name}
			var c search.Pane
			pid := ""
			if len(r.Panes) == 1 {
				p := r.Panes[0]
				names = append(names, p.Branch, p.Folder, p.Name, p.Label)
				pid = p.ID
				c = merge(v.content(r.ID, true), v.content(p.ID, false))
			}
			if h, ok := search.Score(names, c, terms); ok {
				v.pick(pid, &h)
				f.winMatch[i], f.winHit[i], best[i] = true, &h, h.Score
				if len(r.Panes) == 1 {
					f.panes[i] = []int{0}
					f.paneMatch[i][0], f.paneHit[i][0] = true, &h
				}
			}
		}
		if f.winMatch[i] || len(f.panes[i]) > 0 {
			f.wins = append(f.wins, i)
		}
	}
	if len(terms) > 0 {
		sort.SliceStable(f.wins, func(a, b int) bool { return best[f.wins[a]] > best[f.wins[b]] })
	}
	return f
}

// hlSegs draws text in w cells with the runes at pos in the highlight
// style: matched characters in accent and bold.
func hlSegs(text string, pos []int, w int, base style) []seg {
	t := Truncate(sanitize(text), w)
	if len(pos) == 0 {
		return []seg{{pad(t, w), base}}
	}
	hl := style{fg: Mauve, bold: true, bg: base.bg}
	on := map[int]bool{}
	for _, p := range pos {
		on[p] = true
	}
	var out []seg
	var cur []rune
	curHL := false
	flush := func() {
		if len(cur) > 0 {
			st := base
			if curHL {
				st = hl
			}
			out = append(out, seg{string(cur), st})
			cur = nil
		}
	}
	r := []rune(t)
	trunc := len(r) > 0 && r[len(r)-1] == '…' && t != sanitize(text)
	for i, c := range r {
		h := on[i] && !(trunc && i == len(r)-1)
		if h != curHL {
			flush()
			curHL = h
		}
		cur = append(cur, c)
	}
	flush()
	if pw := w - Width(t); pw > 0 {
		out = append(out, seg{strings.Repeat(" ", pw), base})
	}
	return out
}

// snippetLine is a content hit under an item: the source glyph, then the
// matched line around the match, redacted, matches highlighted.
func snippetLine(h *search.Hit, w int) piece {
	return piece{kind: pieceInfo, text: h.Glyph + " " + search.CleanCached(h.Glyph, h.Snippet), fg: Overlay0, snip: h}
}

// fuzzySnippet is fuzzy.Snippet: the line cut to w cells around pos.
func fuzzySnippet(line string, pos []int, w int) (string, []int) {
	return fuzzy.Snippet(line, pos, w)
}
