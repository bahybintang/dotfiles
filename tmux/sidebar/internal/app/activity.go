package app

import (
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// outcomeFor is how long an outcome glyph stays in the footer; a failure
// stays until the next outcome or until the log is opened.
const outcomeFor = 2 * time.Second

// indicator is the footer's outcome glyph.
type indicator struct {
	glyph  string
	until  time.Time
	sticky bool // a failure: kept until seen
}

// set takes an activity glyph: the outcome glyphs replace the current
// one; anything else (an information line) leaves it.
func (ind *indicator) set(glyph string, now time.Time) bool {
	switch glyph {
	case namer.GlyphDone, namer.GlyphSkip, namer.GlyphFallback, namer.GlyphFail:
	default:
		return false
	}
	ind.glyph, ind.until, ind.sticky = glyph, now.Add(outcomeFor), glyph == namer.GlyphFail
	return true
}

// current is the glyph to show at now, "" when it expired.
func (ind *indicator) current(now time.Time) string {
	if ind.glyph == "" || (!ind.sticky && !now.Before(ind.until)) {
		return ""
	}
	return ind.glyph
}

// seen clears a failure once the log was opened.
func (ind *indicator) seen() {
	if ind.sticky {
		*ind = indicator{}
	}
}

// act records something the sidebar did: a line in the activity log and
// the footer's glyph.
func (s *Sidebar) act(glyph, text string) {
	s.logAct(glyph, text)
	s.outcome(glyph)
}

// logAct writes an activity line without touching the footer.
func (s *Sidebar) logAct(glyph, text string) {
	namer.LogActivity(glyph, text)
	s.logOff = namer.ActivitySize() // our own line: already shown
	if s.logOpen {
		s.logLines = append(s.logLines, namer.ActivityLine(time.Now(), glyph, text))
	}
}

// actErr records an action's outcome: done, or failed with the error.
func (s *Sidebar) actErr(err error, done string) {
	if err != nil {
		logf("%s: %v", done, err)
		s.act(namer.GlyphFail, done+" failed: "+err.Error())
		return
	}
	s.act(namer.GlyphDone, done)
}

// outcome shows an outcome glyph, and redraws when it expires.
func (s *Sidebar) outcome(glyph string) {
	if s.ind.set(glyph, time.Now()) && glyph != namer.GlyphFail && s.actC != nil {
		time.AfterFunc(outcomeFor+50*time.Millisecond, func() { signal1(s.actC) })
	}
}

// readActivity takes the lines other processes (the namer, the hooks)
// appended since the last read: the newest outcome glyph shows, and an
// open log view grows.
func (s *Sidebar) readActivity() {
	size := namer.ActivitySize()
	if size < s.logOff {
		s.logOff = 0 // capped meanwhile
	}
	lines := namer.ReadActivity(s.logOff)
	s.logOff = size
	for _, l := range lines {
		_, g, _ := namer.ParseActivity(l)
		s.outcome(g)
	}
	if s.logOpen {
		s.logLines = append(s.logLines, lines...)
		if over := len(s.logLines) - namer.ActivityKeep; over > 0 {
			s.logLines = s.logLines[over:]
		}
	}
}

// running is how many tasks are under way: items being named, a resize,
// a scrollback capture once the footer shows it.
func (s *Sidebar) running() int {
	n := 0
	for _, r := range s.rows {
		if r.Naming {
			n++
		}
		for _, p := range r.Panes {
			if p.Naming {
				n++
			}
		}
	}
	if s.dragging {
		n++
	}
	if s.capturing(time.Now()) {
		n++
	}
	return n
}

// openLog shows the activity log in place of the list.
func (s *Sidebar) openLog() {
	s.enterKbd()
	s.setOpen, s.search, s.edit = false, nil, nil
	s.logOpen, s.logBack = true, 0
	s.logLines = namer.ReadActivity(0)
	s.logOff = namer.ActivitySize()
	s.ind.seen()
}

// logKey is a key while the log view is open.
func (s *Sidebar) logKey(k ui.Key) bool {
	g := s.pendingG
	s.pendingG = false
	r := rune(0)
	if k.Name == "" {
		r = k.Rune
	}
	page := max(1, s.layout().ListH-2)
	switch {
	case k.Name == "down" || k.Name == "ctrl-n" || r == 'j':
		s.logBack--
	case k.Name == "up" || k.Name == "ctrl-p" || r == 'k':
		s.logBack++
	case k.Name == "ctrl-d":
		s.logBack -= page / 2
	case k.Name == "ctrl-u":
		s.logBack += page / 2
	case k.Name == "pgdn" || k.Name == "ctrl-f":
		s.logBack -= page
	case k.Name == "pgup" || k.Name == "ctrl-b":
		s.logBack += page
	case r == 'G':
		s.logBack = 0
	case r == 'g':
		if g {
			s.logBack = len(s.logLines)
		} else {
			s.pendingG = true
		}
	case k.Name == "esc" || k.Name == "ctrl-c" || r == 'L' || r == 'q':
		s.logOpen = false
	default:
		return false
	}
	s.logBack = min(max(s.logBack, 0), max(0, len(s.logLines)-1))
	return true
}
