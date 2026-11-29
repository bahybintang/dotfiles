// Command tmux-sidebar is a window-list sidebar for tmux. main only
// dispatches subcommands; each lives in internal/.
package main

import (
	"fmt"
	"os"
	"sort"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/app"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/hooks"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
)

// commands maps a subcommand to its handler. Add new ones here.
var commands = map[string]func(args []string) int{
	"start":            app.Start,
	"stop":             app.Stop,
	"toggle-pin":       app.TogglePin,
	"refresh":          app.Refresh,
	"resurrect-filter": app.ResurrectFilter,
	"ui":               app.RunUI, // internal: the program in the sidebar pane
	"msg":              app.Msg,   // internal: menu and confirm callbacks
	"name":             namer.Main,
	"hook":             hooks.Main, // Claude Code hooks (JSON on stdin)
}

func usage() {
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Fprintf(os.Stderr, "usage: tmux-sidebar <command> [args]\ncommands: %v\n", names)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd, ok := commands[os.Args[1]]
	if !ok {
		usage()
		os.Exit(2)
	}
	os.Exit(cmd(os.Args[2:]))
}
