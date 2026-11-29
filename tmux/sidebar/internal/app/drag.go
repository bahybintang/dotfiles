package app

import (
	"fmt"
	"strconv"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/settings"
)

// Dragging the border between the sidebar and the user's panes resizes
// the tiled spacer pane under the sidebar (tmux's MouseDrag1Border). The
// sidebar adopts the spacer's width as it changes, and once the drag
// settles keeps it as the Width setting.
const (
	// collapseBelow: an expanded sidebar dragged narrower collapses to
	// the rail; expandAbove: the rail dragged wider expands. The band
	// between them is the hysteresis: a width in it keeps the state.
	collapseBelow = 24
	expandAbove   = 26
	dragSettle    = 300 * time.Millisecond
)

// DragWidth is what a dragged spacer width means: whether the sidebar is
// pinned (expanded and tiled) and its live width while pinned. A live
// width may be under minWidth while the drag goes on; it is clamped when
// the drag settles.
func DragWidth(pinned bool, dragged int) (bool, int) {
	if pinned {
		if dragged < collapseBelow {
			return false, 0
		}
		return true, min(dragged, maxWidth)
	}
	if dragged > expandAbove {
		return true, min(max(dragged, minWidth), maxWidth)
	}
	return false, 0
}

// adoptDrag follows a drag of the active window's spacer border. A spacer
// width that changed while the window's width did not is the user's drag
// (a client resize changes both); it is adopted, not fought.
func (s *Sidebar) adoptDrag() {
	active := s.snap.ActiveWindow()
	if active == nil || active.Zoomed {
		return
	}
	if s.winW == nil {
		s.winW = map[string]int{}
	}
	if s.spW == nil {
		s.spW = map[string]int{}
	}
	prevW, known := s.winW[active.ID]
	s.winW[active.ID] = active.Width
	sp := s.snap.RolePanes(active.ID, RoleSpacer)
	if len(sp) == 0 {
		return
	}
	w := sp[0].Width
	prevSp, spKnown := s.spW[active.ID]
	s.spW[active.ID] = w
	// Ours: the width setting changed and the spacer has not followed yet
	// (it did not move since the last sync). Not a drag either: the
	// window was resized with it.
	if !known || !spKnown || prevW != active.Width || w == prevSp || w == s.spacerWidth() {
		return
	}
	pinned, live := DragWidth(s.pinned, w)
	if pinned != s.pinned {
		s.pinned = pinned
		s.expanded = pinned || s.kbd
		if pinned {
			s.tm.Run("set -gu @tmux_sidebar_collapsed")
		} else {
			s.tm.Run("set -g @tmux_sidebar_collapsed 1")
			s.hover, s.hoverPane = -1, -1
		}
	}
	if pinned {
		s.expW = live
	}
	s.dragging = true
	if s.dragT != nil {
		s.dragT.Stop()
	}
	s.dragT = time.AfterFunc(dragSettle, func() { signal1(s.dragC) })
}

// onDragSettled keeps the dragged width: clamped to minWidth..maxWidth,
// in the settings file and @tmux_sidebar_width.
func (s *Sidebar) onDragSettled() {
	s.dragging, s.dragT = false, nil
	if !s.pinned {
		// Released inside the hysteresis band: back to the rail's width,
		// which reconcile skipped while the drag was going on.
		if active := s.snap.ActiveWindow(); active != nil {
			if sp := s.snap.RolePanes(active.ID, RoleSpacer); len(sp) > 0 && sp[0].Width != s.spacerWidth() {
				s.tm.Run(fmt.Sprintf("resize-pane -t %s -x %d", sp[0].ID, s.spacerWidth()))
			}
		}
		return
	}
	w := min(max(s.expW, minWidth), maxWidth)
	s.expW = w
	_, terr := s.tm.Run("set -g @tmux_sidebar_width " + strconv.Itoa(w))
	if err := s.setSetting("width", func(c *settings.Settings) { c.Width = w }); err != nil || terr != nil {
		s.act(namer.GlyphFail, "width not saved")
		return
	}
	s.act(namer.GlyphDone, "width "+strconv.Itoa(w))
}
