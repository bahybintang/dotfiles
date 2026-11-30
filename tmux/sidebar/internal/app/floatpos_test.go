package app

import "testing"

// Layouts as tmux 3.8 prints #{window_layout}: the sidebar %14 floating
// ("z") between two stacked panes, and the same after it was moved last.
const (
	layoutBetween = `{"V":2,"L":{"t":"h","w":200,"h":50,"x":0,"y":0,"c":[{"t":"p","w":46,"h":50,"x":0,"y":0,"l":1,"i":1,"I":"%5"},{"t":"v","w":153,"h":50,"x":47,"y":0,"c":[{"t":"p","w":153,"h":16,"x":47,"y":0,"a":true,"i":2,"I":"%1"},{"t":"p","w":46,"h":50,"x":0,"y":0,"i":4,"z":0,"I":"%14"},{"t":"p","w":153,"h":33,"x":47,"y":17,"l":0,"i":3,"I":"%7"}]}]}}`
	layoutLast    = `{"V":2,"L":{"t":"h","w":200,"h":50,"x":0,"y":0,"c":[{"t":"p","w":46,"h":50,"x":0,"y":0,"l":1,"i":1,"I":"%5"},{"t":"v","w":153,"h":50,"x":47,"y":0,"c":[{"t":"p","w":153,"h":16,"x":47,"y":0,"a":true,"i":2,"I":"%1"},{"t":"p","w":153,"h":33,"x":47,"y":17,"l":0,"i":3,"I":"%7"},{"t":"p","w":46,"h":50,"x":0,"y":0,"i":4,"z":0,"I":"%14"}]}]}}`
	// Another floating pane after the sidebar does not count.
	layoutFloatAfter = `{"V":2,"L":{"t":"v","w":200,"h":50,"x":0,"y":0,"c":[{"t":"p","w":200,"h":25,"x":0,"y":0,"I":"%1"},{"t":"p","w":46,"h":50,"x":0,"y":0,"z":0,"I":"%14"},{"t":"p","w":50,"h":10,"x":60,"y":5,"z":1,"I":"%20"}]}}`
)

func TestFloatMisplaced(t *testing.T) {
	for _, c := range []struct {
		name, layout, pane string
		want               bool
	}{
		{"between stacked panes", layoutBetween, "%14", true},
		{"last child", layoutLast, "%14", false},
		{"only floats after", layoutFloatAfter, "%14", false},
		{"pane not in layout", layoutBetween, "%99", false},
		{"empty", "", "%14", false},
		{"old string layout", "b25d,200x50,0,0{46x50,0,0,1,153x50,47,0,2}", "%14", false},
	} {
		if got := floatMisplaced(c.layout, c.pane); got != c.want {
			t.Errorf("%s: floatMisplaced = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFloatTarget(t *testing.T) {
	win := Window{ID: "@2", Width: 200, Height: 50}
	snap := Snapshot{Panes: []Pane{
		{Window: "@2", ID: "%5", Role: RoleSpacer, Left: 0, Top: 0, Width: 46, Height: 50},
		{Window: "@2", ID: "%14", Role: RoleSidebar, Floating: true, Left: 0, Top: 0, Width: 200, Height: 50},
		{Window: "@2", ID: "%1", Left: 47, Top: 0, Width: 153, Height: 16},
		{Window: "@2", ID: "%7", Left: 47, Top: 17, Width: 153, Height: 33},
		{Window: "@3", ID: "%9", Left: 0, Top: 0, Width: 200, Height: 50},
	}}
	if got := floatTarget(&snap, &win); got != "%7" {
		t.Errorf("floatTarget = %q, want the bottom-right pane %%7", got)
	}
	if got := floatTarget(&Snapshot{}, &win); got != "@2" {
		t.Errorf("floatTarget with no panes = %q, want the window", got)
	}
}
