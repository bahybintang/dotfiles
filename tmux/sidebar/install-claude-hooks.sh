#!/bin/bash
# Merge the tmux-sidebar Claude Code hooks (claude-hooks.json, next to this
# script) into ~/.claude/settings.json. A hook whose command is already there
# is not added twice; every other setting is left as it is.

set -e

readonly SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
readonly SCRIPT_NAME="$(basename "$0")"
readonly FRAGMENT="$SCRIPT_DIR/claude-hooks.json"
readonly DEFAULT_LOG="$HOME/.local/share/tmux-sidebar/claude-hooks.log"
LOG_FILE=""

function log {
  local -r level="$1"
  local -r message="$2"
  local -r timestamp=$(date +"%Y-%m-%d %H:%M:%S")
  >&2 echo -e "${timestamp} [${level}] [$SCRIPT_NAME] ${message}"
  if [[ -n "$LOG_FILE" ]]; then
    echo -e "${timestamp} [${level}] [$SCRIPT_NAME] ${message}" >> "$LOG_FILE"
  fi
}

function log_info {
  local -r message="$1"
  log "INFO" "$message"
}

function log_warn {
  local -r message="$1"
  log "WARN" "$message"
}

function log_error {
  local -r message="$1"
  log "ERROR" "$message"
}

function print_usage {
  echo
  echo "Usage: $SCRIPT_NAME [OPTIONS]"
  echo
  echo "Merge the tmux-sidebar hooks into Claude Code's settings.json. Dry run unless --apply."
  echo
  echo "Options:"
  echo
  echo -e "  --apply\t\tWrite the merged settings (keeps a .bak next to it)."
  echo -e "  --settings\t\tSettings file. Optional. Default: ~/.claude/settings.json"
  echo -e "  --log-file\t\tAppend log lines here. Default: $DEFAULT_LOG"
  echo -e "  --no-log-file\t\tTerminal only, write no log file."
  echo
  echo "Example:"
  echo
  echo "  $SCRIPT_NAME --apply"
}

function assert_is_installed {
  local -r name="$1"
  if [[ ! $(command -v "$name") ]]; then
    log_error "The binary '$name' is required by this script but is not installed or in the system's PATH."
    exit 1
  fi
}

# Prints the merged settings on stdout.
function merged_settings {
  local -r settings="$1"
  # Our own entries are replaced, not merged by command: a hook whose command
  # stays the same but whose matcher changes would otherwise never update.
  jq --slurpfile frag "$FRAGMENT" '
    def ours: (.hooks // []) | any(.command | test("tmux-sidebar hook"));
    $frag[0] as $f
    | .preferredNotifChannel = $f.preferredNotifChannel
    | .hooks = ((.hooks // {}) | map_values(map(select(ours | not)))
                | with_entries(select(.value | length > 0)))
    | reduce ($f.hooks | to_entries[]) as $e (.;
        .hooks[$e.key] = ((.hooks[$e.key] // []) + $e.value))
  ' "$settings" || return 1
}

function main {
  local apply="false"
  local settings="$HOME/.claude/settings.json"
  local log_file_arg="$DEFAULT_LOG"

  while [[ $# -gt 0 ]]; do
    local key="$1"
    case "$key" in
      --apply)
        apply="true"
        ;;
      --settings)
        settings="$2"
        shift
        ;;
      --log-file)
        log_file_arg="$2"
        shift
        ;;
      --no-log-file)
        log_file_arg=""
        ;;
      --help)
        print_usage
        exit
        ;;
      *)
        log_error "Unrecognized argument: $key"
        print_usage
        exit 1
        ;;
    esac
    shift
  done

  if [[ -n "$log_file_arg" ]]; then
    mkdir -p "$(dirname "$log_file_arg")"
    LOG_FILE="$log_file_arg"
  fi
  assert_is_installed jq

  if [[ ! -s "$settings" ]]; then
    log_warn "$settings missing or empty, starting from {}"
    if [[ "$apply" == "true" ]]; then
      mkdir -p "$(dirname "$settings")"
      echo '{}' > "$settings"
    fi
  fi

  local merged current
  if [[ -s "$settings" ]]; then
    merged="$(merged_settings "$settings")"
    current="$(jq . "$settings")"
  else
    merged="$(echo '{}' | jq --slurpfile frag "$FRAGMENT" '$frag[0]')"
    current="{}"
  fi

  if [[ "$merged" == "$current" ]]; then
    log_info "tmux-sidebar hooks already present in $settings, nothing to do"
    return 0
  fi

  if [[ "$apply" == "false" ]]; then
    log_info "would update $settings to:"
    printf '%s\n' "$merged"
    log_info "nothing changed. Re-run with --apply."
    return 0
  fi

  cp "$settings" "$settings.bak"
  local -r tmp="$(mktemp "$settings.XXXXXX")"
  printf '%s\n' "$merged" > "$tmp"
  mv "$tmp" "$settings"
  log_info "merged tmux-sidebar hooks into $settings (backup: $settings.bak)"
}

main "$@"
