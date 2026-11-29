// Package layout edits tmux window layout strings: the legacy
// "csum,WxH,X,Y{...}" form and the tmux 3.8 JSON form ({"V":2,"L":{...}}).
// Its one job is removing panes (the sidebar and its spacer) and giving
// their space back to a neighbour, so select-layout accepts the result.
package layout

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Node is a layout cell. Type is "p" (pane), "h" (children left to right)
// or "v" (children top to bottom).
type Node struct {
	Type       string
	W, H, X, Y int
	Pane       string // "%12" for JSON, "12" for legacy
	Floating   bool
	Children   []*Node
	extra      map[string]json.RawMessage // JSON keys we do not interpret
}

// RemovePanes removes every pane whose id is in drop (ids with or without
// "%") and returns the new layout string. ok is false when nothing tiled is
// left, in which case the input is returned unchanged.
func RemovePanes(s string, drop map[string]bool) (out string, removed int, ok bool) {
	norm := map[string]bool{}
	for k := range drop {
		norm[strings.TrimPrefix(k, "%")] = true
	}
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "{") {
		return removeJSON(s, norm)
	}
	return removeLegacy(s, norm)
}

// remove deletes matching leaves under n. It returns the replacement for n
// (nil when n itself goes) and the number of panes removed.
func remove(n *Node, drop map[string]bool) (*Node, int) {
	if n.Type == "p" {
		if drop[strings.TrimPrefix(n.Pane, "%")] {
			return nil, 1
		}
		return n, 0
	}
	total := 0
	kept := n.Children[:0:0]
	for i := 0; i < len(n.Children); i++ {
		c := n.Children[i]
		r, k := remove(c, drop)
		total += k
		if r != nil {
			kept = append(kept, r)
			continue
		}
		if c.Floating {
			continue
		}
		// Give the freed cell (plus its separator) to the next tiled
		// sibling, else the previous one.
		if next := nextTiled(n.Children, i); next != nil {
			if n.Type == "h" {
				grow(next, c.X, -1, c.W+1, 0)
			} else {
				grow(next, -1, c.Y, 0, c.H+1)
			}
		} else if prev := lastTiled(kept); prev != nil {
			if n.Type == "h" {
				grow(prev, -1, -1, c.W+1, 0)
			} else {
				grow(prev, -1, -1, 0, c.H+1)
			}
		}
	}
	n.Children = kept
	tiled := 0
	var only *Node
	for _, c := range kept {
		if !c.Floating {
			tiled++
			only = c
		}
	}
	switch {
	case tiled == 0:
		return nil, total
	case tiled == 1 && len(kept) == 1 && n.Type != "p":
		// A container with one child is that child.
		only.X, only.Y, only.W, only.H = n.X, n.Y, n.W, n.H
		fitChildren(only)
		return only, total
	}
	return n, total
}

func nextTiled(cs []*Node, i int) *Node {
	for j := i + 1; j < len(cs); j++ {
		if !cs[j].Floating {
			return cs[j]
		}
	}
	return nil
}

func lastTiled(cs []*Node) *Node {
	for j := len(cs) - 1; j >= 0; j-- {
		if !cs[j].Floating {
			return cs[j]
		}
	}
	return nil
}

// grow widens n by dw (and/or heightens by dh). newX/newY >= 0 means the
// growth is on the left/top edge and the node now starts there.
func grow(n *Node, newX, newY, dw, dh int) {
	if newX >= 0 {
		n.X = newX
	}
	if newY >= 0 {
		n.Y = newY
	}
	n.W += dw
	n.H += dh
	fitChildren(n)
}

// fitChildren stretches a container's children to its current box,
// handing any difference to the edge children.
func fitChildren(n *Node) {
	var tiled []*Node
	for _, c := range n.Children {
		if !c.Floating {
			tiled = append(tiled, c)
		}
	}
	if len(tiled) == 0 {
		return
	}
	switch n.Type {
	case "h":
		for _, c := range tiled {
			c.Y, c.H = n.Y, n.H
		}
		first, last := tiled[0], tiled[len(tiled)-1]
		if d := first.X - n.X; d != 0 {
			first.W += d
			first.X = n.X
		}
		if d := (n.X + n.W) - (last.X + last.W); d != 0 {
			last.W += d
		}
	case "v":
		for _, c := range tiled {
			c.X, c.W = n.X, n.W
		}
		first, last := tiled[0], tiled[len(tiled)-1]
		if d := first.Y - n.Y; d != 0 {
			first.H += d
			first.Y = n.Y
		}
		if d := (n.Y + n.H) - (last.Y + last.H); d != 0 {
			last.H += d
		}
	}
	for _, c := range tiled {
		fitChildren(c)
	}
}

// ---- legacy format ----

func removeLegacy(s string, drop map[string]bool) (string, int, bool) {
	i := strings.IndexByte(s, ',')
	if i < 0 {
		return s, 0, false
	}
	p := &parser{s: s[i+1:]}
	root, err := p.node()
	if err != nil || p.pos != len(p.s) {
		return s, 0, false
	}
	r, n := remove(root, drop)
	if r == nil {
		return s, n, false
	}
	body := legacyString(r)
	return fmt.Sprintf("%04x,%s", Checksum(body), body), n, true
}

// Checksum is tmux's layout_checksum.
func Checksum(s string) uint16 {
	var c uint16
	for i := 0; i < len(s); i++ {
		c = (c >> 1) + ((c & 1) << 15)
		c += uint16(s[i])
	}
	return c
}

type parser struct {
	s   string
	pos int
}

func (p *parser) int() (int, error) {
	st := p.pos
	for p.pos < len(p.s) && p.s[p.pos] >= '0' && p.s[p.pos] <= '9' {
		p.pos++
	}
	if st == p.pos {
		return 0, fmt.Errorf("layout: number expected at %d", st)
	}
	return strconv.Atoi(p.s[st:p.pos])
}

func (p *parser) expect(b byte) error {
	if p.pos >= len(p.s) || p.s[p.pos] != b {
		return fmt.Errorf("layout: %q expected at %d", b, p.pos)
	}
	p.pos++
	return nil
}

func (p *parser) node() (*Node, error) {
	n := &Node{}
	var err error
	if n.W, err = p.int(); err != nil {
		return nil, err
	}
	if err = p.expect('x'); err != nil {
		return nil, err
	}
	if n.H, err = p.int(); err != nil {
		return nil, err
	}
	if err = p.expect(','); err != nil {
		return nil, err
	}
	if n.X, err = p.int(); err != nil {
		return nil, err
	}
	if err = p.expect(','); err != nil {
		return nil, err
	}
	if n.Y, err = p.int(); err != nil {
		return nil, err
	}
	if p.pos < len(p.s) && (p.s[p.pos] == '{' || p.s[p.pos] == '[') {
		closer := byte('}')
		n.Type = "h"
		if p.s[p.pos] == '[' {
			closer, n.Type = ']', "v"
		}
		p.pos++
		for {
			c, err := p.node()
			if err != nil {
				return nil, err
			}
			n.Children = append(n.Children, c)
			if p.pos < len(p.s) && p.s[p.pos] == ',' {
				p.pos++
				continue
			}
			if err := p.expect(closer); err != nil {
				return nil, err
			}
			return n, nil
		}
	}
	n.Type = "p"
	if p.pos < len(p.s) && p.s[p.pos] == ',' {
		p.pos++
		id, err := p.int()
		if err != nil {
			return nil, err
		}
		n.Pane = strconv.Itoa(id)
	}
	return n, nil
}

func legacyString(n *Node) string {
	var b strings.Builder
	var walk func(n *Node)
	walk = func(n *Node) {
		fmt.Fprintf(&b, "%dx%d,%d,%d", n.W, n.H, n.X, n.Y)
		switch n.Type {
		case "p":
			if n.Pane != "" {
				b.WriteString("," + n.Pane)
			}
		default:
			open, close := "{", "}"
			if n.Type == "v" {
				open, close = "[", "]"
			}
			b.WriteString(open)
			for i, c := range n.Children {
				if i > 0 {
					b.WriteByte(',')
				}
				walk(c)
			}
			b.WriteString(close)
		}
	}
	walk(n)
	return b.String()
}

// ---- JSON format ----

func decodeJSON(raw json.RawMessage) (*Node, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	n := &Node{extra: map[string]json.RawMessage{}}
	for k, v := range m {
		var err error
		switch k {
		case "t":
			err = json.Unmarshal(v, &n.Type)
		case "w":
			err = json.Unmarshal(v, &n.W)
		case "h":
			err = json.Unmarshal(v, &n.H)
		case "x":
			err = json.Unmarshal(v, &n.X)
		case "y":
			err = json.Unmarshal(v, &n.Y)
		case "I":
			err = json.Unmarshal(v, &n.Pane)
		case "c":
			var cs []json.RawMessage
			if err = json.Unmarshal(v, &cs); err == nil {
				for _, c := range cs {
					cn, err := decodeJSON(c)
					if err != nil {
						return nil, err
					}
					n.Children = append(n.Children, cn)
				}
			}
		case "z":
			n.Floating = true
			n.extra[k] = v
		default:
			n.extra[k] = v
		}
		if err != nil {
			return nil, err
		}
	}
	return n, nil
}

// encodeJSON writes keys in tmux's own order so unchanged layouts stay
// byte-identical (resurrect diffs saves against the last one).
func encodeJSON(b *bytes.Buffer, n *Node) {
	first := true
	kv := func(k string, v any) {
		if !first {
			b.WriteByte(',')
		}
		first = false
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		switch vv := v.(type) {
		case json.RawMessage:
			b.Write(vv)
		default:
			vb, _ := json.Marshal(vv)
			b.Write(vb)
		}
	}
	b.WriteByte('{')
	kv("t", n.Type)
	kv("w", n.W)
	kv("h", n.H)
	kv("x", n.X)
	kv("y", n.Y)
	if len(n.Children) > 0 {
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.WriteString(`"c":[`)
		for i, c := range n.Children {
			if i > 0 {
				b.WriteByte(',')
			}
			encodeJSON(b, c)
		}
		b.WriteByte(']')
	}
	for _, k := range []string{"l", "a", "i", "z"} {
		if v, ok := n.extra[k]; ok {
			kv(k, v)
		}
	}
	for k, v := range n.extra {
		switch k {
		case "l", "a", "i", "z":
			continue
		}
		kv(k, v)
	}
	if n.Pane != "" {
		kv("I", n.Pane)
	}
	b.WriteByte('}')
}

func leaves(n *Node, f func(*Node)) {
	if n.Type == "p" {
		f(n)
		return
	}
	for _, c := range n.Children {
		leaves(c, f)
	}
}

func removeJSON(s string, drop map[string]bool) (string, int, bool) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &top); err != nil {
		return s, 0, false
	}
	root, err := decodeJSON(top["L"])
	if err != nil {
		return s, 0, false
	}
	hadActive := false
	leaves(root, func(n *Node) {
		if _, ok := n.extra["a"]; ok && !drop[strings.TrimPrefix(n.Pane, "%")] {
			hadActive = true
		}
	})
	r, removed := remove(root, drop)
	if r == nil {
		return s, removed, false
	}
	if removed == 0 {
		return s, 0, true
	}
	// "i" is the pane index in layout order; keep it dense.
	idx := 0
	var firstTiled *Node
	leaves(r, func(n *Node) {
		if _, ok := n.extra["i"]; ok {
			n.extra["i"] = json.RawMessage(strconv.Itoa(idx))
		}
		idx++
		if firstTiled == nil && !n.Floating {
			firstTiled = n
		}
	})
	if !hadActive && firstTiled != nil {
		firstTiled.extra["a"] = json.RawMessage("true")
	}
	var b bytes.Buffer
	b.WriteByte('{')
	b.WriteString(`"V":`)
	if v, ok := top["V"]; ok {
		b.Write(v)
	} else {
		b.WriteString("2")
	}
	b.WriteString(`,"L":`)
	encodeJSON(&b, r)
	b.WriteByte('}')
	return b.String(), removed, true
}

// PaneIDs lists the pane ids in a layout string, in layout order.
func PaneIDs(s string) []string {
	s = strings.TrimSpace(s)
	var root *Node
	if strings.HasPrefix(s, "{") {
		var top map[string]json.RawMessage
		if json.Unmarshal([]byte(s), &top) != nil {
			return nil
		}
		var err error
		if root, err = decodeJSON(top["L"]); err != nil {
			return nil
		}
	} else if i := strings.IndexByte(s, ','); i >= 0 {
		p := &parser{s: s[i+1:]}
		var err error
		if root, err = p.node(); err != nil {
			return nil
		}
	}
	if root == nil {
		return nil
	}
	var ids []string
	leaves(root, func(n *Node) { ids = append(ids, n.Pane) })
	return ids
}
