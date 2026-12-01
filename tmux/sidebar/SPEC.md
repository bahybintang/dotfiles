# tmux-sidebar spec

The agreed behaviour of the tmux sidebar in this directory. It is the source
of truth for anyone (human or agent) changing the sidebar: read it before
editing, and update it in the same commit when a decision changes.

Status legend: **[done]** shipped on `master`, **[done]** being built on branch
`shell-pane-names`, **[todo]** agreed, not started.

## 0. Design rules (apply everywhere, including mockups in messages)

- **Glyph and the number or text it labels are separated by one space**:
  `● 1`, `≡ 3`, `◐ 1`, `✓ 2`, `$ 93%`, never `●1` / `≡3`. Two spaces between
  separate items on the same line (`≡ 3  ● 1`).
- **Window number and title: one space** (`1 dotfiles`), no reserved empty
  glyph column on headers.
- Gaps: small between panes (a `│` connector line), slightly bigger between
  windows (one blank line); no double spacing on the rail.
- Every rendered line is exactly the pane width, at every width 16..80.
- Before showing a layout to the user (mockup or screenshot), check it
  against these rules.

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
  expanded sidebar narrower than ~24 collapses it, with hysteresis. The
  rail's last column (next to the border) opens no hover overlay, which
  would cover the border; a left drag started within one column of an
  open overlay's right edge resizes the same way (released past ~26 it
  pins the sidebar at that width; narrower, or no movement, keeps the
  rail). **[done]**
- **The user's own pane borders stay draggable with the mouse**, up/down
  as well as left/right. tmux 3.8 keeps a floating pane's cell in the
  tiled layout tree, after the pane that was active when it was created,
  and its border search breaks on a floating cell between two stacked
  panes (dragging their border does nothing). The sidebar's floating pane
  is therefore created after the window's bottom-right pane (the deepest
  last child, where a floating cell hides no border), and the sync moves
  it there again (at most every 2 s, never mid-drag or zoomed) when the
  active window's layout shows a tiled cell after it. The control client
  attaches with `new-layouts` so `#{window_layout}` is the JSON form that
  lists floating cells. **[done]**
- **tmux's own pane moves cannot break it.** The spacer (the tiled left
  column the floating sidebar covers) and the sidebar are panes to tmux:
  `swap-pane` (`prefix+{` / `}`, which wraps from the last pane onto the
  spacer), `rotate-window` and the layout keys move them like any other.
  The sync kills a spacer that is no longer the full-height left column
  and recreates it, and swaps a tiled sidebar back with the floating user
  pane that took its cell (the one at 0,0 first). The user panes keep the
  order the swap gave them. **[done]**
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
- **Panes** are listed with dim `├ │ └` tree glyphs under windows with 2+
  real panes. A single-pane window's pane is drawn untreed under the
  header, with the pane's own name (`claude: <task>`, a shell pane's model
  name) on its item line, its ⌁ / pin marks, and search matching it. The
  header is the window and the pane's lines are the pane, in a single-pane
  window too: two cursor stops, two hover/click targets, each with its own
  rename, lock and auto-name (§5). In compact view an idle, unnamed lone
  shell has no line of its own (nothing to show), so only its header is a
  stop. **[done]**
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
- **Background: the terminal's, a shade darker** (×0.8 a channel; Catppuccin
  Mocha's base comes out as its mantle). Asked with OSC 11 (tmux answers
  with the colour its client's terminal reported) at start, on resize and
  on a colour scheme change (mode 2031, DSR 997), so a new terminal theme
  follows. No reply: no background of its own. A window's done/attention
  flash still tints it. With a translucent terminal the shade stays
  translucent only if the terminal applies its opacity to painted cells
  (Ghostty: `background-opacity-cells = true`, set in this repo's config).
  **[done]**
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

- Click a window header: go to that window; the sidebar takes focus (like
  a tmux pane), for j/k. Click a pane line: go to that pane and focus it
  (out of keyboard mode; an unpinned overlay collapses). Click a user pane:
  focus returns there and an expanded overlay collapses (format-only
  `MouseDown1Pane` counter). **[done]**
- Double-click: inline rename. Right-click: menu (Rename, Close, Move up/down,
  New window here, Re-run auto-name; pane rows: Rename pane, Close pane,
  Move up/down, Move to window…, Break to new window, Re-run auto-name).
  "Move to window…" opens a second menu: every other window (keys 1-9),
  then "New window". On a row with a hand-made (locked) name the last item
  is "Unlock & auto-name" / "Unlock & auto-name pane" instead: the only menu
  way back to auto-naming (clears the lock, then names like `R`). Drag a window header: reorder windows. Drag a pane line: onto
  another pane of its window it swaps with it; onto another window's
  header or pane it joins that window as its last pane. While a drag
  is held (from its first motion) it shows: the dragged item dims, the
  drop target gets a peach `▎` and a peach bold name (every line of a
  target window; only the target pane's for a swap), and the footer says
  what the release does: `⇅ move to 3 notes`, `⇄ swap with zsh · api`,
  `→ join 3 notes`, or, over nothing droppable, `⇅ drag onto a window` /
  `⇄ drag onto a pane or window`. `+` row: new window.
  Middle-click: close (confirm if a non-shell process runs). **[done]**
- Wheel scrolls the list without taking focus. **[done]**

## 4. Keyboard

- `prefix+e` focuses the sidebar with the cursor on the active window's
  active pane's line (in a single-pane window too; `k` goes up to the
  window's header), so `r` / `R` / `U` / `a` right after act on the pane
  the user is looking at; the cursor stays put
  when the sidebar already has focus, and goes back where it was when
  focus returns within 2 s of leaving. `prefix+W` collapse/expand. `prefix+w`
  stays tmux's tree chooser. `prefix+,` / `prefix+.` inline rename of the
  current window / pane (tmux prompt fallback when the sidebar is missing,
  the window is zoomed, or the pane has no line of its own). Manual names
  are locked, a window's and a pane's separately: renaming one never
  locks or changes the other. Renaming a pane by hand renews its window's
  summary (unless the window is locked). **[done]**
- A name is manual (locked: `@name_locked` / `@pane_name_locked`) when set
  by inline rename (`r`, double-click, `prefix+,` / `prefix+.`) or by a
  plain `rename-window` or `new-window -n` outside the sidebar (tmux's
  `automatic-rename` is off and the window name differs from
  `@name_applied`, the name the namer last applied, unset counting as
  different; locked on the next sync). A window tmux still names itself
  (`zsh`, automatic-rename on) is not locked; the namer sets
  `@name_applied` in the same command as its `rename-window`, so its own
  names never lock; a window it named before `@name_applied` existed
  (`@name_at` set) adopts its current name instead. Unlocking a window
  sets `@name_applied` to its current name in the same command, or the
  sync that follows would lock it again before the namer runs. No automatic or manual refresh touches a locked name: zsh trigger,
  hook, periodic refresh, `R` and "Refresh all" make no call and no rename.
  `R` on a locked row logs `· <id> locked, kept` and the footer hints lead
  with `U unlock` (yellow) for 3 s. Locked names show a dim pin (Nerd Font
  U+F435, `⌖` with `TMUX_SIDEBAR_ASCII=1`) in the mark column, expanded
  view only. **[done]**
- `U` on the cursor's row: unlock & auto-name (clears the lock and the
  input hash behind the hand-made name, then names like `R`: one model
  call even with an unchanged input, and the hand-made name is replaced;
  see §5). Hint `U unlock`, dropped before `R refresh`. Settings → Actions
  "Unlock all & refresh names": a second Enter within 3 s (the row reads
  "press Enter again to confirm") clears every lock in the session (and
  the hash behind each locked name), then runs "Refresh all". **[done]**
- `a` (and the menu's "Re-run auto-name") on the cursor's row: re-run
  auto-name for real. Like `U`, and the input hash of an unlocked name
  goes too, so the row is named again even when nothing new was logged
  (where `R` logs "unchanged, no call" and changes nothing): a pane, or a
  window of several panes, with one model call; a single pane's window by
  taking its pane's name. On a pane line it never touches the window's
  lock, and a locked window name stays. **[done]**
- Focused keys: `j`/`k` ↑/↓ move (scrolloff 2), `gg`/`G`, `Ctrl-d`/`Ctrl-u`
  half page, `PgUp`/`PgDn` `Ctrl-f`/`Ctrl-b` page **[done]**,
  `h` parent window, Enter/`l` go there, `/` search (↑/↓ Ctrl-n/p move among
  the matches on screen, content-only matches included; the first result
  is selected when results appear and the cursor stays on its item, not
  its index, when the list re-ranks; Esc clears), `r` rename, `x` close, `n` new window, `c` compact
  **[done]**, `s` settings **[done]**, `R` refresh name **[done]**, `a` re-run auto-name **[done]**, `L` activity
  log **[done]**, Esc/`q`/Ctrl-c back to the previous pane. **[done core]**
- **Rearranging** (cursor row; the cursor follows what moved, so a key
  repeats the move): `K` / `J` move up / down. A window header swaps with
  the window above / below (`swap-window`). A pane line swaps with the
  pane before / after it in its window (`swap-pane -d`); past its window's
  first pane it joins the window above as that window's last pane, past
  its last it joins the window below as the first (`join-pane -d`, side
  by side when the target pane is at least twice as wide as tall, else
  stacked), and past the first / last window it breaks out into a new
  window on that side. A lone pane at the list's end stays. `m` on a pane
  line: the "Move to window…" menu; `b`: break it out into a new window
  after its own (`break-pane -d -a`; a window's only pane stays). The
  active window's only pane moving out takes the client with it (the
  emptied window closes, §1 reconcile). A move renews both windows'
  summary names (§5). **[done]**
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
- **Window and pane names are separate.** Each pane is named from its own
  input; a window is a **summary of its panes' names** (`SummaryInput`:
  the user panes' current names, hand-made ones included, active pane
  first, each once, plus their folders). A window with one user pane takes
  that pane's name (a Claude pane's without `claude: `), no model call; a
  window with several makes one call to label what the names share,
  skipped when the names are the ones it was last made from. The window
  is renewed whenever a run changes one of its panes' names, and when it
  is itself the target; a locked window name is never replaced. With
  shell pane naming off, shell panes have no names, so a window none of
  whose panes is named is named from the panes' own context as before
  (the Claude task, else the last ~10 commands across panes + folders),
  and the zsh trigger keeps its old rules for it. **[done]**
- **Targets**: `R`, `U`, `a`, the menu, "Refresh all" and the periodic
  refresh name the row they are on: a window header the window
  (`--window @N`), a pane line that pane (`--pane %N`, or `--window @N
  --claude-pane %N --pane-only` for Claude), in a single-pane window too.
  "Refresh all" names each window's panes first, then the window.
  **[done]**
- Naming input (one builder per kind, `Gather` / `ShellPaneInput` /
  `PaneInput`, hashed by `inputHash`, the hash stored is the hash of what
  the model got): logged commands + folders; the foreground program only
  when nothing was logged (`pane_current_command` flips between the shell
  and whatever a loop runs, which made every `R` a new input and a model
  call). Claude panes: the last 3 prompts of the session, newest first
  (the hook keeps the ring in the pane's prompt file on every prompt; the
  first prompt alone made reruns reproduce the old name), then the
  session's latest `ai-title` and `last-prompt` records from its
  transcript (`@claude_transcript`, read only under `~/.claude/projects`
  through the same safe opener as search, last 2 MB only; a missing,
  unreadable or outside path adds nothing, so the input is what it was
  before). Both are redacted, on one line, part of the hash (a new
  `ai-title` is new input), and a `last-prompt` already among the 3
  prompts is not repeated. A Claude input stays within 2 KB (title 120 B,
  latest prompt 300 B, folder 200 B, the prompts take the rest, cuts
  marked `…`). **[done]**
- Panes: Claude panes `claude: <task>` from their own prompts (in a
  single-pane window too); **shell panes get model names too** from that
  pane's own commands, after the 2nd command and on repo/folder change, at
  most once a minute per pane (a folder change inside the minute is named
  by the next command after it). **[done]**
- A fallback never replaces a model's name on an automatic run (trigger or
  refresh): the result is dropped and the model name kept, `@name_at`
  untouched. A fallback name is replaced by the next result. `--force`
  (manual) takes whatever comes, but never replaces a locked name.
  **[done]**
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
  still skips the model when unchanged and says so; skip locked names.
  **[done]**
- **Unlock gives a fresh name**: `U`, menu "Unlock & auto-name" and
  settings "Unlock all & refresh names" clear the lock **and** the input
  hash behind each locked name (`@name_input` / `@pane_name_input`): a
  hand-made name was not made from that input, so the next naming makes
  exactly one model call even when nothing new was logged and replaces
  it. `R` afterwards with nothing new makes no call again. Unlock all
  clears the hash of locked names only; unlocked names keep theirs and
  still skip when unchanged. `U` on an unlocked row is `R`. **[done]**
- Command log: pure-zsh `preexec` per pane (no spawn per command), commands
  starting with a space never logged, secrets redacted (shared Go/zsh rule
  table, 100+ cases). **[done]**

## 5b. Content search

- `/` search also matches what happens INSIDE each pane. Full design:
  `research/content-search.md` (adopted). **[done]**
- Sources and weights: name/folder/branch 1.0; model description +
  keywords 0.8 (returned by the existing naming call as
  `{"title","desc","keywords"}`, same input-hash gate, no extra calls);
  command log 0.6; Claude transcript 0.5 (path stored by the hooks from
  `transcript_path`; extract prompts, assistant text, `ai-title`,
  `last-prompt`; ≤ 200 lines / 32 KB per pane in memory; parse fails
  closed; only a regular file under `~/.claude/projects` (symlinks resolved,
  opened non-blocking and no-follow), records over 64 KB skipped, the
  first read done off the event loop); a Claude pane's stored prompts 0.5
  too, with or without a readable transcript: the hooks' ring of the last
  3 prompts plus the current `@pane_prompt` (a prompt or a `▷` reply
  preview), redacted, one search line per prompt line, a preview that
  repeats a ring prompt dropped, and a line the transcript already holds
  (a preview cut with `…` that starts one) not listed twice; scrollback 0.4 (captured only while
  search is open, depth 100/300/1000 default 300, clamped to 1000, ≤ 64 KB
  per pane and 1 MB total, freed on close). All panes are captured when
  search opens and on `Ctrl-r`; every 2 s after that only panes whose
  `history_size` or `pane_activity` changed, and nothing while no real
  client has focus; at most 8 captures per control command.
- Matching: fzf-v2-style fuzzy scoring for names; for content each query
  word must match within one line (substring or word starts, capped span).
- UI: tree kept, windows/panes ordered by score, matched characters
  highlighted, one dim snippet line per pane marked by source (`#` desc,
  `$` command, `›` transcript or stored prompt, `≡` scrollback); `Tab` cycles a pane's hits,
  `Ctrl-r` refreshes.
- Enter (or a click) on a result whose shown hit (the best, or the one
  `Tab` picked) is a scrollback hit goes there as usual, then lands on the
  match: `copy-mode`, `-X history-bottom`, `-X search-backward-text` with
  the matched text (first to last matched character of that line, or the
  longest matched run past 120 characters), single-quoted for tmux's
  parser; `-text` because `search-backward` takes a regex, and no `#`
  doubling because a search string is not format-expanded (both checked on
  a private server, tmux 3.8). Every other hit just goes there. **[done]**
- Captures run off the event loop (one at a time; a refresh tick while one
  runs captures nothing; a newer full capture supersedes it). **[done]**
- Jobs (registry, all on by default): `pane_describe`, `transcript_index`,
  `search_scrollback`; scrollback depth setting.
- Privacy: only the existing redacted naming input reaches a model;
  scrollback/transcript text never written to disk; every snippet redacted
  before drawing, plus a mask for long base64/hex runs.
- Build order: (a) scorer, highlighting, command log, transcripts;
  (b) description/keywords; (c) scrollback (benchmark capture latency on a
  private server before fixing the default depth).

## 5c. Claude usage

- A compact usage block at the bottom (above the footer separator) for
  every Claude account managed by cswap (the user switches between 2).
  **[done]**
- Source: cswap, never the API directly and never tokens: only
  `cswap list --json` (read-only; 5 s timeout, off the event loop, env
  without `TMUX`). Per account `number`, `alias` (when set), `active`,
  `usageStatus` (`relogin_required` = dead login), `usage.fiveHour{pct,
  countdown}`, `usage.sevenDay{pct,countdown,aheadOfPace}`, extra-usage
  `usage.spend{pct}`; `email` / organisation are never read. Parsed
  defensively: a missing or mistyped key is skipped, an account without a
  number dropped, an email-like alias hidden. Trigger: kqueue/inotify on
  cswap's `cache/usage.json` (`~/.claude-swap-backup/cache` on macOS,
  `$XDG_DATA_HOME/claude-swap/cache` on Linux; re-watched after each event,
  the file is replaced), refreshed by the `cswap-auto` loop every ~10 s,
  plus the job's fallback interval (default 5 min); at most one `cswap` run
  per minute (a request inside it runs when the minute is up).
- Expanded, one line per account, fitted to the width by dropping the
  countdown, the alias, the 7d bar, the 5h bar, the spend, then 7d:
  `● 1  5h ▰▱▱▱ 19%  7d ▱▱▱▱ 12%  $ 93%  3h34m` (green `●` active; bars of 4
  cells, colour by level: green < 60, yellow < 85, red ≥ 85; a peach `↑`
  after the 7d percent when ahead of pace; the dim countdown is the reset
  of whichever window is used more), a dead login `  2  re-login` (yellow)
  aligned with the active row. Rail: the active account's ` 5h ▰▱▱▱ 19%`
  only. Not drawn on a pane too short to keep 6 list lines.
- Job "Claude usage" (on, interval 1/5/15 min); hidden when cswap is missing
  or the job is off. Activity glyph and log only on a fetch error, once per
  distinct error until a fetch succeeds (the last data stays). **[done]**

## 6. Activity feedback and log

Rule: anything the sidebar (or a process it started) does is visible while it
happens and its outcome is shown briefly; words live in a log, not the UI.
**[done]**

- Footer: glyph only, before the clock. `⠋` working (`⠋ 2` for two tasks),
  then for 2 s: `✓` green done, `·` dim skipped/unchanged, `⌁` yellow
  fallback used, `✕` red failed (stays until the log is opened).
- Search capture: an open or `Ctrl-r` capture spins in the footer from its
  start and logs `search: captured N panes in X ms`; a 2 s refresh spins
  only once it has run 150 ms. The outcome glyph (`✓`, `·` when a refresh
  changed nothing) shows only after a capture that took over 150 ms, so the
  cheap refreshes never flash the footer; an error is `✕` and logged (a pane
  closed mid-capture is not an error). **[done]**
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
