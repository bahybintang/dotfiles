package namer

import (
	"context"
	"errors"
)

func init() {
	Register(Provider{ID: "local", New: func() Namer { return localNamer{} }})
}

// localNamer names without a model: the foreground command and folder
// ("k9s · prod-eu"), else a window's first pane name, else Claude's
// session name, else the folder or repo.
type localNamer struct{}

func (localNamer) Name(_ context.Context, in Input) (string, error) {
	folder := ""
	if len(in.Folders) > 0 {
		folder = in.Folders[0]
	}
	switch {
	case in.Fg != "" && folder != "":
		return in.Fg + " · " + folder, nil
	case in.Fg != "":
		return in.Fg, nil
	case len(in.PaneNames) > 0:
		return WindowName(in.PaneNames[0]), nil
	case in.ClaudeName != "":
		return in.ClaudeName, nil
	case folder != "":
		return folder, nil
	}
	return "", errors.New("nothing to name from")
}
