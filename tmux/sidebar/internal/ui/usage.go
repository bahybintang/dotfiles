package ui

import (
	"math"
	"strconv"
	"strings"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/usage"
)

// usageMinList is how many list lines the usage block leaves at least:
// on a short pane it is not drawn.
const usageMinList = 6

// usageLines are the usage block's lines (SPEC §5c), drawn above the
// footer's separator: expanded, one per account; on the rail, the active
// account's 5h only. None without data or room.
func (v View) usageLines() [][]seg {
	if len(v.Usage) == 0 {
		return nil
	}
	w := v.inner()
	var out [][]seg
	if !v.Expanded() {
		for _, a := range v.Usage {
			if a.Active && !a.Relogin && a.Five != nil {
				out = append(out, append([]seg{{" ", style{}}}, windowSegs("5h", a.Five, true)...))
			}
		}
	} else {
		for _, a := range v.Usage {
			out = append(out, UsageLine(a, w))
		}
	}
	if v.Height < footerLines+len(out)+usageMinList {
		return nil
	}
	return out
}

// usageOpts are what an account line shows; fit drops them, least useful
// first, until the line fits.
type usageOpts struct{ countdown, alias, bars7, bars5, spend, seven bool }

// UsageLine is one account: `● 1  5h ▰▰▱▱ 19%  7d ▰▱▱▱ 12%  $ 93%  3h30m`
// (SPEC §0: one space between a glyph and what it labels, two between
// items), or `  2  re-login` for a dead login, in w cells.
func UsageLine(a usage.Account, w int) []seg {
	o := usageOpts{true, true, true, true, true, true}
	steps := []func(*usageOpts){
		func(o *usageOpts) { o.countdown = false },
		func(o *usageOpts) { o.alias = false },
		func(o *usageOpts) { o.bars7 = false },
		func(o *usageOpts) { o.bars5 = false },
		func(o *usageOpts) { o.spend = false },
		func(o *usageOpts) { o.seven = false },
	}
	line := accountSegs(a, o)
	for _, drop := range steps {
		if segsWidth(line) <= w {
			break
		}
		drop(&o)
		line = accountSegs(a, o)
	}
	return line
}

func accountSegs(a usage.Account, o usageOpts) []seg {
	mark, num := seg{" ", style{}}, style{fg: Subtext0}
	if a.Active {
		mark, num = seg{"●", style{fg: Green}}, style{fg: Text, bold: true}
	}
	segs := []seg{{" ", style{}}, mark, {" ", style{}}, {strconv.Itoa(a.Number), num}}
	if o.alias && a.Alias != "" {
		segs = append(segs, seg{" " + a.Alias, style{fg: Overlay1}})
	}
	gap := seg{"  ", style{}}
	if a.Relogin {
		return append(segs, gap, seg{"re-login", style{fg: Yellow}})
	}
	if a.Five != nil {
		segs = append(append(segs, gap), windowSegs("5h", a.Five, o.bars5)...)
	}
	if o.seven && a.Seven != nil {
		segs = append(append(segs, gap), windowSegs("7d", a.Seven, o.bars7)...)
		if a.Seven.Ahead {
			segs = append(segs, seg{" ↑", style{fg: Peach}})
		}
	}
	if o.spend && a.Spend != nil {
		segs = append(segs, gap, seg{"$", style{fg: Overlay1}}, seg{" " + pct(*a.Spend), style{fg: level(*a.Spend)}})
	}
	if o.countdown {
		// The binding window's reset: whichever is used more.
		bind := a.Five
		if a.Seven != nil && (bind == nil || a.Seven.Pct > bind.Pct) {
			bind = a.Seven
		}
		if bind != nil && bind.Countdown != "" {
			segs = append(segs, gap, seg{bind.Countdown, style{fg: Overlay0}})
		}
	}
	return segs
}

// windowSegs is `5h ▰▰▱▱ 19%`: the label, a 4-cell bar (optional) and the
// percent, coloured by level.
func windowSegs(label string, win *usage.Window, bars bool) []seg {
	st := style{fg: level(win.Pct)}
	segs := []seg{{label, style{fg: Overlay1}}}
	if bars {
		n := int(math.Round(min(max(win.Pct, 0), 100) / 25))
		segs = append(segs, seg{" " + strings.Repeat("▰", n) + strings.Repeat("▱", 4-n), st})
	}
	return append(segs, seg{" " + pct(win.Pct), st})
}

func pct(p float64) string { return strconv.Itoa(int(math.Round(p))) + "%" }

// level is the colour of a usage percent: green below 60, yellow below
// 85, red from 85.
func level(p float64) string {
	switch {
	case p >= 85:
		return Red
	case p >= 60:
		return Yellow
	}
	return Green
}
