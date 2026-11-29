# Fuzzy content search: research and recommendation

Research only. Today `/` runs `matchWords` (`internal/ui/render.go`): substrings of name/branch/folder.
## 1. Recommendation

Search five local sources per pane, score with one fuzzy scorer, keep the best hit per pane.
Build in this order: (a) scorer + highlighting + command log + transcripts (no new model cost,
best signal for "what was I doing"); (b) description/keywords (one prompt change); (c) scrollback.

| Pri | Source | Where it lives | Weight | Latency | Memory | Tokens | Freshness | Privacy |
|---|---|---|---|---|---|---|---|---|
| 1 | name, folder, branch | memory (today) | 1.0 | 0 | 0 | 0 | live | visible anyway |
| 2 | model desc + keywords | pane options, set at naming | 0.8 | 0 | ~200 B/pane | ~+60 out, no extra call | per rename | input already redacted |
| 3 | command log (20 cmds) | existing cmdlog files | 0.6 | ~1-2 ms open | ~2 KB/pane | 0 | per command | already redacted |
| 4 | Claude transcript text | in-memory index, delta reads | 0.5 | ~1-5 ms open | ≤ 32 KB/pane | 0 | on open + Stop | redact at index |
| 5 | scrollback (shell panes) | captured on open, freed on close | 0.4 | ~10-40 ms open | ≤ 1 MB transient | 0 | on open, 2 s | output secrets: rules miss some |

`~` = estimate; capture latency unmeasured (SPEC §10: benchmark on a private server first).

## 2. Findings that drive this

- A 3.3 MB transcript held ~1 KB of user prompts and ~11 KB of assistant text; the rest is tool
  results, attachments, request metadata. Recent local transcripts: median 2.3 MB, p90 11.6 MB,
  max 238 MB. So extract text and never hold the file. Transcripts also carry `ai-title` (Claude's
  own Haiku title) and `last-prompt` records, and hooks already receive `transcript_path`. The
  JSONL format is internal and changes between versions [1].
- Claude's "session search" is title search: the CLI picker labels rows by name, AI title,
  summary or a prompt and filters on those [1]; users report it misses content and build grep
  tools [3][4]. Desktop offers group/sort/filter; content lookup means asking Claude [2];
  claude.ai past-chat search is a model tool, not a local fuzzy box [5]. "Claude-like" therefore
  means good titles plus a content layer, which is this design.
- fzf v2 is a Smith-Waterman variant without mismatches, O(nm): match 16, gap -3/-1, boundary 8
  (whitespace 10, delimiter 9), camel 7, consecutive 4, first char x2; bonuses cancel past ~8-char
  gaps; greedy v1 fallback on large input [6]. Right for names, too loose for kilobytes of text
  (any query hits scattered letters).

## 3. Data model

- `@pane_desc` (1 line, ≤ 80 chars), `@pane_keywords` (≤ 8 words `[a-z0-9-]`, ≤ 120 chars), set
  in the same `set` batch as the name and gated by the same input hash, so token discipline is
  unchanged. Read in the existing `list-panes` format. Local fallback: keywords = command
  basenames + repo, no desc.
- The model returns `{"title","desc","keywords"}`; validate each field, and if the reply is not
  JSON treat it as the title (today's behaviour). Model input stays today's redacted
  commands/prompt + folder/repo. Scrollback and transcripts never reach a model.
- Transcript index, sidebar memory only: per Claude pane `{path, offset, ring ≤ 200 lines / 32
  KB}`. Path from a hook-set `@claude_transcript` (UserPromptSubmit/SessionStart), not rebuilt
  from project-dir mangling. Keep user prompts, assistant `text`, `ai-title`, tool names with
  `file_path` and Bash `command`. Skip tool results, thinking, attachments, sidechains. Prefilter
  raw lines by `"type":` bytes before `json.Unmarshal`; cold start reads only the last 8 MB;
  redact each kept line.
- Scrollback: one control-mode `Run` batching `capture-pane -p -J -S -<depth> -t %N` per shell
  pane (no spawn). Skip panes running claude (transcript covers them); alternate-screen apps give
  the visible screen only. Drop blank/duplicate lines; cap 64 KB/pane, 1 MB total. Matched
  unredacted in memory (20 regexes over 1 MB is too slow per open); snippets are redacted at
  render (≤ 20 lines) plus a snippet-only rule masking base64/hex runs ≥ 32 chars.

## 4. Search-time pipeline and budget

On open, async: names render at once (0 ms); cmdlogs (~1-2 ms), transcript deltas (~1-5 ms;
cold index ~50-100 ms in a goroutine) and scrollback (~10-40 ms for 20 panes x 300 lines) merge
in as they arrive. While open: re-capture dirty panes at most every 2 s (a ticker alive only
while search is open, like the spinner); re-read transcript deltas on Stop; `Ctrl-r` forces.
Close frees the corpus. Per keystroke: score ≤ 1 MB in ≤ 5 ms; no debounce under that cap.

## 5. Matching and ranking (new `internal/fuzzy`, stdlib only, ~250 lines)

- Terms AND, smart case, `'term` exact. Short fields (name, folder, branch, desc, keywords):
  fzf-v2-style scorer with the constants above; returns rune positions for highlighting.
- Long sources (commands, transcript, scrollback): per line, every term in ONE line, a term
  matches only as substring or word-prefix chain ("pay pod" hits "payments-api pod"), span ≤ 2x
  term length; greedy v1 precheck rejects most lines in O(n).
- Pane score = max over sources of weight x score, + recency bonus for newer lines. Windows
  ordered by their best pane, panes by score, ties by index; cursor on the top hit. This
  replaces today's stable tree order: record it in SPEC §4.

## 6. UI

- Keep the window/pane tree and grouping. Matched characters in names in accent, bold (as VS
  Code highlights label/description/detail [7] and telescope applies per-entry ranges [8]).
- A content hit adds one dim snippet line under its item, in place of the prompt preview while
  searching (height unchanged): `<glyph> …context around the match…`, centred on the first
  matched term, matches highlighted. Glyphs: `#` desc/keywords, `$` command, `›` Claude, `≡`
  scrollback. No snippet when the visible name matched. Compact view: highlight only.
- Keys: today's set, plus `Tab`/`S-Tab` cycle that pane's hits, `Ctrl-r` refresh. Phase (c):
  Enter on a scrollback hit opens `copy-mode` + `search-backward` on the matched text.
- Footer hints `⏎ go  tab next hit  esc clear`; activity glyph spins while capturing.

## 7. Jobs and settings

| ID | Label | Kind | Default |
|---|---|---|---|
| `pane_describe` | Describe panes for search | Triggered, UsesModel (same call, no budget change) | on |
| `transcript_index` | Search Claude transcripts | Event (open + Stop) | on |
| `search_scrollback` | Search pane scrollback | Event (open) | on |

Plus Scrollback depth 100/300/1000 lines (`h`/`l`, default 300, `@tmux_sidebar_search_depth`).

## 8. Privacy rules

Only today's redacted naming input reaches a model (desc/keywords derive from it). Scrollback and
transcript text live in sidebar memory only: never on disk, in tmux options, the activity log or a
model. Everything drawn passes `Redact` plus the blob rule. Leading-space commands stay out of
cmdlog but show in scrollback, hence its switch. No transcript file, no hits; SessionEnd drops it.

## 9. Risks

- Internal transcript schema [1]: fixture tests, fail closed to "no transcript hits".
- Redaction targets command lines, not output: scrollback snippets can show secrets it misses.
- Fuzzy over long text gives false positives: per-line + span cap, tuned with tests.
- RSS: caps hold ~10 MB; never read a 238 MB transcript whole. Model keywords may be invented.
- Capture latency unmeasured; score ordering changes today's name-search behaviour.

## Sources

[1] https://code.claude.com/docs/en/sessions · [2] https://code.claude.com/docs/en/desktop ·
[3] https://dev.to/coolcorexix/i-had-1063-claude-code-conversations-and-couldnt-find-anything-so-i-built-claude-grep-45k2 ·
[4] https://claudeissues.com/issue/34098-feature-fuzzy-search-for-resume-session-picker · [5] https://support.claude.com/en/articles/11817273 ·
[6] https://github.com/junegunn/fzf/blob/master/src/algo/algo.go · [7] https://code.visualstudio.com/api/references/vscode-api#QuickPickOptions ·
[8] https://github.com/nvim-telescope/telescope.nvim/blob/master/doc/telescope.txt
