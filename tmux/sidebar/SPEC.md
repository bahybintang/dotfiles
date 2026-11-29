# tmux-sidebar spec

The agreed behaviour of the tmux sidebar in this directory. It is the source
of truth for anyone (human or agent) changing the sidebar: read it before
editing, and update it in the same commit when a decision changes.

Status legend: **[done]** shipped on `master`, **[done]** being built on branch
`shell-pane-names`, **[todo]** agreed, not started.

## 1. Shape and placement

- One Go binary, `tmux-sidebar` (`tmux/sidebar`), installed to
  `~/.local/bin/tmux-sidebar` by `install.sh` (latest stable Go via gvm,
  rebuilt only when sources or the Go version change). **[done]**
- One sidebar process per attached session; it follows the active window.
  Sessions with no attached client (e.g. `cswap-auto`) get none. **[done]**
- Lightweight: stdlib + `golang.org/x/sys` only, no TUI framework, ~3.7 MB
  binary, ~10 MB RSS, ~0% CPU idle. No polling: tmux control-mode events,
  kqueue/inotify, a once-a-minute tick, a spinner ticker only while
  something is busy. **[done]**
- Default **expanded and tiled**: 40 columns beside the panes, never over
  them. Width setting 28..80 (`@tmux_sidebar_width`). **[done]**
- **Collapse** to a 16-column rail with `prefix+W` or the `‹`/`›` button;
  persisted (`@tmux_sidebar_collapsed`). Hovering the rail opens a temporary
  overlay at the expanded width. **[done]**
- **Drag to resize** like a tmux pane: dragging the border reflows live and
  persists the width; dragging a rail wider than ~24 expands it, dragging an
  expanded sidebar narrower than ~24 collapses it, with hysteresis. **[done]**
- Status bar off while the sidebar runs; it comes back if the sidebar is
  missing or crashes. **[done]**

## 2. Layout and look

Visual reference: hiroppy/tmux-agent-sidebar (MIT); approach borrowed, code
our own. Catppuccin Mocha palette, JetBrainsMono Nerd Font.

- **Summary line** at the top: `≡ 3   ● 1   ◐ 1   ✓ 1   ○ 1   ✕ 1` (windows,
  running, waiting for you, done-unvisited, idle Claude, failed). One space
  between glyph and count, two between items; zero counts hidden, `≡` always
  shown. Right side: buttons (compact, settings `⚙`, collapse `‹`). **[done]**
- `/  search` row under it (expanded). **[done]**
- **Window group**: header `▎ N title` (one space; no reserved glyph column on headers;
  title one gap after the number), then items indented. **[done]**
- **Panes** are listed only under windows with 2+ real panes, with dim
  `├ │ └` tree glyphs. Single-pane windows show the window's own item lines.
  **[done]**
- **Spacing**: between pane items one spacer line holding only the dim `│`
  connector (small gap); between windows exactly one blank line (slightly
  bigger). **[done]**
- Item lines: status glyph + name + right-aligned elapsed time; branch line
  `<U+E0A0 branch>` in teal (fallback `⎇` with `TMUX_SIDEBAR_ASCII=1`),
  hidden with the "Show git branch" setting off (a non-repo pane's folder
  line stays; search still matches branch names);
  yellow wait reason ("permission required", "waiting for selection"…); prompt
  preview (user prompt, or `▷ ` last reply), max 2 lines with `…`. **[done]**
- Status glyphs: running `●` (colour pulses green), waiting `◐` yellow,
  done-unvisited `✓` teal, idle `○`, failed `✕` red, plain shell none.
  Attention overrides the glyph colour to yellow. **[done]**
- Active window/pane: accent `▎` marker. Keyboard cursor: soft background
  fill, only while the sidebar has focus. No other fills. **[done]**
- **Collapsed rail**: summary line, one blank line, windows one per line with
  NO blank lines between them, names aligned in one column, one blank line,
  `+ new`. **[done]**
- Long lists **scroll**; the layout never changes compactness on its own.
  `▲ N more` / `▼ N more` indicators (rail: `▲`/`▼`), clickable. **[done]**
- **Compact view** is an explicit toggle (`c`, a summary-line button, a
  setting), off by default: one line per item, no info lines. **[done]**
- Footer: session name + clock; key hints while focused (§4); activity glyph
  (§6). **[done]**

## 3. Mouse

- Click a row: go to that window/pane; the sidebar takes focus (like a tmux
  pane). Click a user pane: focus returns there and an expanded overlay
  collapses (format-only `MouseDown1Pane` counter). **[done]**
- Double-click: inline rename. Right-click: menu (Rename, Close, Move up/down,
  New window here, Re-run auto-name; pane rows: Rename pane, Close pane,
  Re-run auto-name). Drag a row: reorder windows. `+` row: new window.
  Middle-click: close (confirm if a non-shell process runs). **[done]**
- Wheel scrolls the list without taking focus. **[done]**

## 4. Keyboard

- `prefix+e` focuses the sidebar. `prefix+W` collapse/expand. `prefix+w`
  stays tmux's tree chooser. `prefix+,` / `prefix+.` inline rename of the
  current window / pane (tmux prompt fallback when the sidebar is missing,
  zoomed window, or a single pane). Manual names are locked. **[done]**
- Focused keys: `j`/`k` ↑/↓ move (scrolloff 2), `gg`/`G`, `Ctrl-d`/`Ctrl-u`
  half page, `PgUp`/`PgDn` `Ctrl-f`/`Ctrl-b` page **[done]**,
  `h` parent window, Enter/`l` go there, `/` search (↑/↓ Ctrl-n/p move among
  matches, Esc clears), `r` rename, `x` close, `n` new window, `c` compact
  **[done]**, `s` settings **[done]**, `R` refresh name **[done]**, `L` activity
  log **[done]**, Esc/`q`/Ctrl-c back to the previous pane. **[done core]**
- Footer hints while focused, dropped from the right to fit, `esc` always
  kept: `j/k move  ⏎ go  r rename  esc back`; search and edit have their own
  sets. **[done]**

## 5. Naming

- Provider chain from `~/.config/tmux-sidebar/config.toml`
  (`providers = ["claude", "local"]`): `claude -p --model haiku` (alias, never
  a hard-coded model id), no tools/settings/MCP, prompt on stdin, child env
  without `TMUX`/`TMUX_PANE`, `TMUX_SIDEBAR_NAMER=1` recursion guard, 10 s
  timeout, backoff 5 min doubling to 1 h; `local` fallback marks names with a
  dim `⌁`. 2-4 lowercase words, ≤ 24 chars, trailing stopwords trimmed.
  **[done]**
- Windows: Claude pane's task wins; otherwise the last ~10 commands across the
  window's panes + folders. **[done]**
- Panes: Claude panes `claude: <task>`; **shell panes get model names too**
  from that pane's own commands, after the 2nd command and on repo/folder
  change, at most once a minute per pane (a folder change inside the
  minute is named by the next command after it); a single-pane window gets
  window + pane name from one call. **[done]**
- A fallback never replaces a model's name on an automatic run (trigger or
  refresh): the result is dropped and the model name kept, `@name_at`
  untouched. A fallback name is replaced by the next result. `--force`
  takes whatever comes. **[done]**
- **Token discipline**: never call the model unless the naming input
  (redacted commands/prompt + folder/repo) hash differs from the one behind
  the current name; applies to every trigger. **[done]**
- **Refresh**: on the minute tick, an unlocked item is due when it is older
  than the refresh interval (default 30 min) AND has new context (≥ 5 new
  commands, or a new Claude prompt) AND the input hash changed. At most one
  model call per minute per session. A refresh that finds the input
  unchanged (or drops a fallback) records `@name_checked` /
  `@pane_name_checked`, and the item is not due again for another
  interval. The minute's due items (oldest first, up to 4) run as one
  chain that goes on to the next only when a run made no model call (exit
  status 3), so an unchanged item never uses up the minute. **[done]**
- Manual: `R`, menu "Re-run auto-name", settings "Refresh all names now";
  still skips the model when unchanged and says so. **[done]**
- Command log: pure-zsh `preexec` per pane (no spawn per command), commands
  starting with a space never logged, secrets redacted (shared Go/zsh rule
  table, 100+ cases). **[done]**

## 5b. Content search

- `/` search also matches what happens INSIDE each pane. Full design:
  `research/content-search.md` (adopted). **[done; Enter on a scrollback
  hit opening copy-mode search: todo]**
- Sources and weights: name/folder/branch 1.0; model description +
  keywords 0.8 (returned by the existing naming call as
  `{"title","desc","keywords"}`, same input-hash gate, no extra calls);
  command log 0.6; Claude transcript 0.5 (path stored by the hooks from
  `transcript_path`; extract prompts, assistant text, `ai-title`,
  `last-prompt`; ≤ 200 lines / 32 KB per pane in memory; parse fails
  closed; only a regular file under `~/.claude/projects` (symlinks resolved,
  opened non-blocking and no-follow), records over 64 KB skipped, the
  first read done off the event loop); scrollback 0.4 (captured only while
  search is open, depth 100/300/1000 default 300, clamped to 1000, ≤ 64 KB
  per pane and 1 MB total, freed on close). All panes are captured when
  search opens and on `Ctrl-r`; every 2 s after that only panes whose
  `history_size` or `pane_activity` changed, and nothing while no real
  client has focus; at most 8 captures per control command.
- Matching: fzf-v2-style fuzzy scoring for names; for content each query
  word must match within one line (substring or word starts, capped span).
- UI: tree kept, windows/panes ordered by score, matched characters
  highlighted, one dim snippet line per pane marked by source (`#` desc,
  `$` command, `›` transcript, `≡` scrollback); `Tab` cycles a pane's hits,
  `Ctrl-r` refreshes.
- Jobs (registry, all on by default): `pane_describe`, `transcript_index`,
  `search_scrollback`; scrollback depth setting.
- Privacy: only the existing redacted naming input reaches a model;
  scrollback/transcript text never written to disk; every snippet redacted
  before drawing, plus a mask for long base64/hex runs.
- Build order: (a) scorer, highlighting, command log, transcripts;
  (b) description/keywords; (c) scrollback (benchmark capture latency on a
  private server before fixing the default depth).

## 6. Activity feedback and log

Rule: anything the sidebar (or a process it started) does is visible while it
happens and its outcome is shown briefly; words live in a log, not the UI.
**[done]**

- Footer: glyph only, before the clock. `⠋` working (`⠋2` for two tasks),
  then for 2 s: `✓` green done, `·` dim skipped/unchanged, `⌁` yellow
  fallback used, `✕` red failed (stays until the log is opened).
- Row: small dim spinner in the status column while that item is being named;
  name dims. The namer sets `@naming` to the unix time it started and
  clears it in a defer; the sidebar ignores and unsets a mark older than
  20 s (2 × the model timeout), so a killed namer leaves no spinner.
- Activity log: one line per action, `HH:MM glyph text` ≤ 60 chars, at
  `$TMPDIR/tmux-sidebar-<uid>/activity.log` (0600, append, capped 500 lines,
  redacted); written by the sidebar, the namer and the hooks; picked up via
  the file watcher. Open with a click on the footer glyph, `L`, or Settings;
  shown in the list area, scrollable, Esc closes.

## 7. Jobs and settings (architecture)

Rule: every background job or job-like function is registered in one job
registry with an enable switch and, where periodic, a tunable interval; the
registry schedules it, honours the switches, reports start/outcome to §6, and
enforces the model-call budget. New jobs appear in Settings automatically.
**[done]**

- Jobs: window auto-naming, shell-pane auto-naming, name refresh, continuum
  autosave trigger, stale-Claude check, branch/cwd watcher, desktop banner,
  toasts, activity-log trimming, clock (listed, not disable-able).
- Settings menu (`⚙` button, `s`): generated job rows plus Compact view,
  Start collapsed, Width, Show prompt previews, Show elapsed time, Show git
  branch (`show_branch`, default on), Name after N commands, Provider
  (claude→local / local only; a hand-written list shows "custom" and is
  kept until cycled), Refresh all names now, Show activity log. `j`/`k`,
  Enter/Space/click toggle, `h`/`l` cycle, Esc.
- Persisted in `~/.config/tmux-sidebar/config.toml` (own minimal writer,
  atomic and fsynced, written through a symlink, keeps unknown keys;
  `[jobs.<id>] enabled/interval`), mirrored to tmux options
  `@tmux_sidebar_*` for the hooks and namer. A change rereads the file and
  writes only its own key; a key whose value is malformed (an array or
  string never closed) is not rewritten (`✕` in the activity log). Each
  minute tick reloads the file when its mtime/size changed, mirrors and
  applies the keys that changed: another sidebar's change or a hand edit
  takes effect without a restart.

## 8. Live updates

- Folder/command changes: control-mode subscription on every pane
  (`refresh-client -B … %* …`), reload within ~1 s. Branch changes: watch each
  shown repo's HEAD file (none while branch lines are hidden; a HEAD not
  there yet is retried on the next update). No polling, no process per
  `cd`. **[done]**

## 9. Claude Code hooks

- `tmux/sidebar/claude-hooks.json` (committed) merged into
  `~/.claude/settings.json` by `install-claude-hooks.sh --apply` (dry run by
  default; replaces its own entries, keeps everything else);
  `install.sh` runs it. The full settings.json is never committed (public
  repo). **[done]**
- Events: UserPromptSubmit (running, prompt, started_at, naming), Stop (idle,
  `✓` unless attention, `▷` reply preview), Notification (waiting + reason;
  `idle_prompt` ignored), PostToolUse async (back to running only from
  waiting/error/empty), SessionStart (startup/clear reset; resume keeps the
  preview; compact no-op), StopFailure (error), SessionEnd (clear pane
  state). Every hook exits 0, prints nothing, finishes in ~10 ms.
  `preferredNotifChannel: notifications_disabled`; toasts to clients not
  viewing the window, desktop banner only when no client is focused. **[done]**

## 10. Safety rules for anyone working on this

- Never run `tmux` or `tmux-sidebar` against the live default server while
  developing; use a private server through a function
  (`t(){ /opt/homebrew/bin/tmux -L <name> -f <conf> "$@"; }`), call the binary
  with `env -u TMUX TMUX_SIDEBAR_SOCKET=<sock>` after asserting the socket is
  not `*/default`, build test binaries outside `~/.local/bin`.
- The repo is public: no customer names, account ids, hostnames or local
  paths in code, comments or commit messages; sweep before every push.
- Mouse/screenshot tests in Ghostty only on a separate test window, and only
  when it is frontmost.
