// Package namer names tmux windows after the task in them: a Claude task
// prompt, or the recent shell commands and folders of the window's panes.
// Providers are tried in the order of the config file; the first usable
// name wins.
package namer

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Namer turns the window's input into a raw name.
type Namer interface {
	Name(ctx context.Context, in Input) (string, error)
}

// Provider is a registered Namer. Model providers get backoff after
// failures and their output is sanitized; a non-model provider (local) is
// the fallback, and its names are marked with ⌁ in the sidebar.
type Provider struct {
	ID    string
	Model bool
	New   func() Namer
}

var registry = map[string]Provider{}

// Register adds a provider; each provider file calls it from init. Adding
// a provider is one file plus one entry in config.toml.
func Register(p Provider) { registry[p.ID] = p }

// Input is what a window is named from. Only command lines and folder
// names are ever collected, never pane output.
type Input struct {
	// PaneNames are a window's pane names, active pane first: a window is
	// a summary of its panes (SummaryInput). They win over everything.
	PaneNames  []string
	Prompt     string   // Claude task prompt; wins over commands
	Title      string   // the transcript's latest ai-title, redacted; only with Prompt
	LastPrompt string   // the transcript's latest last-prompt, redacted; only with Prompt
	Commands   []string // recent commands across the window's panes, oldest first
	Folders    []string // folder/repo label of each pane, active pane first
	Fg         string   // foreground command of the active pane ("" for a shell)
	ClaudeName string   // Claude session name, for the local fallback
	Key        string   // dominant folder (repo root or cwd) of the window
	PromptPane string   // pane whose prompt is used; not sent to a model
	// Describe asks the model for a description and keywords as well
	// (pane_describe). Not part of the input's hash: it does not change
	// what is named from.
	Describe bool
}

// Empty reports whether there is nothing to name from.
func (in Input) Empty() bool {
	return len(in.PaneNames) == 0 && in.Prompt == "" && len(in.Commands) == 0 && len(in.Folders) == 0 && in.Fg == ""
}

// Bounds on what is sent to a model. A Claude input's text (prompts,
// session title, latest prompt, folder) stays within maxInput bytes.
const (
	maxPrompt     = 1500 // runes of the prompts
	maxTitle      = 120  // bytes of the session title
	maxLastPrompt = 300  // bytes of the transcript's latest prompt
	maxFolder     = 200  // bytes of the folder label
	maxInput      = 2048 // bytes of a Claude input's whole text
)

// clip cuts s to at most runes runes and bytes bytes, marking a cut
// with "…".
func clip(s string, runes, bytes int) string {
	r := []rune(s)
	if len(r) <= runes && len(s) <= bytes {
		return s
	}
	if len(r) > runes {
		r = r[:runes]
	}
	for len(r) > 0 && len(string(r))+len("…") > bytes {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

// Text renders the input for a model. It never starts with "-", so it is
// safe as the last argument of a command line.
func (in Input) Text() string {
	var b strings.Builder
	if len(in.PaneNames) > 0 {
		b.WriteString("Names of the window's panes (label what they share):\n")
		for _, n := range in.PaneNames {
			b.WriteString("- " + clip(n, maxTitle, maxTitle) + "\n")
		}
		if len(in.Folders) > 0 {
			b.WriteString("Folders: " + clip(strings.Join(in.Folders, ", "), maxFolder, maxFolder) + "\n")
		}
		return b.String()
	}
	if in.Prompt != "" {
		const head = "Task prompt:\n"
		var tail strings.Builder
		if in.Title != "" {
			tail.WriteString("Session title: " + clip(in.Title, maxTitle, maxTitle) + "\n")
		}
		if in.LastPrompt != "" {
			tail.WriteString("Latest prompt: " + clip(in.LastPrompt, maxLastPrompt, maxLastPrompt) + "\n")
		}
		if len(in.Folders) > 0 {
			tail.WriteString("Folder: " + clip(in.Folders[0], maxFolder, maxFolder) + "\n")
		}
		b.WriteString(head + clip(in.Prompt, maxPrompt, maxInput-len(head)-1-tail.Len()) + "\n")
		b.WriteString(tail.String())
		return b.String()
	}
	b.WriteString("Recent shell commands (oldest first):\n")
	for _, c := range in.Commands {
		b.WriteString("$ " + c + "\n")
	}
	if in.Fg != "" {
		b.WriteString("Running now: " + in.Fg + "\n")
	}
	if len(in.Folders) > 0 {
		b.WriteString("Folders: " + strings.Join(in.Folders, ", ") + "\n")
	}
	return b.String()
}

// Result is the chosen name and the provider that made it.
type Result struct {
	Name     string
	Provider string
	Fallback bool   // made by a non-model provider
	Desc     string // for search (@pane_desc), "" when none
	Keywords string // for search (@pane_keywords), "" when none
}

// Attempt records why a provider was passed over.
type Attempt struct {
	Provider string
	Err      error
}

// ErrBackoff marks a model provider skipped because it failed recently.
var ErrBackoff = errors.New("backing off after a recent failure")

// errDiscarded marks model output that did not sanitize to a name.
var errDiscarded = errors.New("output discarded by the sanitizer")

// Chain runs the providers in order. backoff returns the state for a model
// provider (nil = no backoff). It returns the first name and every failed
// attempt before it.
func Chain(ctx context.Context, ids []string, in Input, backoff func(id string) *Backoff, now func() time.Time) (Result, []Attempt) {
	var tried []Attempt
	for _, id := range ids {
		p, ok := registry[id]
		if !ok {
			tried = append(tried, Attempt{id, errors.New("unknown provider")})
			continue
		}
		var bo *Backoff
		if p.Model && backoff != nil {
			bo = backoff(id)
		}
		if bo != nil && bo.Active(now()) {
			tried = append(tried, Attempt{id, ErrBackoff})
			continue
		}
		raw, err := p.New().Name(ctx, in)
		if err != nil {
			if bo != nil {
				bo.Fail(now())
			}
			tried = append(tried, Attempt{id, err})
			continue
		}
		name := strings.TrimSpace(raw)
		var desc, kw string
		if p.Model {
			if bo != nil {
				bo.Reset() // the provider answered; a bad answer is not an outage
			}
			var title string
			title, desc, kw = ParseReply(raw)
			name = Sanitize(title)
			if !in.Describe {
				desc, kw = "", ""
			}
		} else if in.Describe {
			kw = LocalKeywords(in)
		}
		if name == "" {
			tried = append(tried, Attempt{id, fmt.Errorf("%w: %.80q", errDiscarded, raw)})
			continue
		}
		return Result{Name: name, Provider: id, Fallback: !p.Model, Desc: desc, Keywords: kw}, tried
	}
	return Result{}, tried
}

// Providers lists the registered provider ids.
func Providers() []string {
	var out []string
	for id := range registry {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
