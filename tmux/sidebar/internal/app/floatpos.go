package app

import (
	"encoding/json"
	"time"
)

// tmux 3.8 keeps a floating pane's cell in the tiled layout tree, right
// after the pane that was active when it was created, and its border search
// (layout_search_by_border) compares each sibling with the one before it. A
// floating cell between two stacked panes makes the border row between
// them match no cell, so dragging it with the mouse does nothing (a
// left-right border at the root still works). A floating cell that is the
// last child of its node never matches a border and hides none, so the
// sidebar is created after the window's bottom-right pane, the deepest last
// child, and moved there again when it is found anywhere else.

// floatTarget is the pane to create the sidebar's floating pane after:
// the tiled pane at win's bottom-right corner, or win itself (its active
// pane) when there is none.
func floatTarget(snap *Snapshot, win *Window) string {
	for _, p := range snap.Panes {
		if p.Window == win.ID && !p.Floating && !p.Dead &&
			p.Left+p.Width == win.Width && p.Top+p.Height == win.Height {
			return p.ID
		}
	}
	return win.ID
}

// layoutCell is a node of tmux 3.8's JSON #{window_layout} ("V":2): "z"
// is present only on a floating cell. Index takes "i" (a number), which
// encoding/json would otherwise match to "I" case-insensitively and fail.
type layoutCell struct {
	ID       string       `json:"I"`
	Index    int          `json:"i"`
	Z        *int         `json:"z"`
	Children []layoutCell `json:"c"`
}

// floatMisplaced reports whether pane's cell has a tiled cell after it
// among its siblings in the layout (the case that breaks border drags).
// A layout that does not parse, or does not hold pane, is not misplaced.
func floatMisplaced(layout, pane string) bool {
	var l struct {
		L layoutCell `json:"L"`
	}
	if layout == "" || json.Unmarshal([]byte(layout), &l) != nil {
		return false
	}
	var walk func(c *layoutCell) (found, bad bool)
	walk = func(c *layoutCell) (bool, bool) {
		for i := range c.Children {
			ch := &c.Children[i]
			if ch.ID == pane {
				for _, after := range c.Children[i+1:] {
					if after.Z == nil {
						return true, true
					}
				}
				return true, false
			}
			if found, bad := walk(ch); found {
				return true, bad
			}
		}
		return false, false
	}
	_, bad := walk(&l.L)
	return bad
}

// refloatEvery limits moving the sidebar's cell: a layout tmux keeps
// putting back must not make every sync a follow.
const refloatEvery = 2 * time.Second
