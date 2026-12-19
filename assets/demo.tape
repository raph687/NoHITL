# Charmbracelet VHS tape — regenerates assets/demo.gif using the real nohitl binary + isolated tmux sockets.
# Run from repository root:
#   vhs assets/demo.tape

Output assets/demo.gif

Require tmux
Require go

Set Shell "bash"
Set FontFamily "DejaVu Sans Mono"
Set FontSize 13
Set Width 1440
Set Height 580
Set Padding 12
Set LineHeight 1.15
Set CursorBlink false
Set Theme "GitHub Dark"
Set Framerate 15
Set TypingSpeed 55ms

Hide
Sleep 500ms
Type "exec env -u TMUX bash --norc --noprofile"
Enter
Sleep 300ms
Set TypingSpeed 2ms

Type 'export DEMO_TMP="/tmp/nohitl_vhs_demo"'
Enter
Type 'cleanup_demo() { env -u TMUX TMUX_TMPDIR="/tmp/nohitl_vhs_demo/tmux" tmux kill-session -t dev 2>/dev/null || true; env -u TMUX tmux -S "/tmp/nohitl_vhs_demo/ui.sock" kill-session -t ui 2>/dev/null || true; rm -rf /tmp/nohitl_vhs_demo; }'
Enter
Type 'trap cleanup_demo EXIT INT TERM'
Enter
Type 'cleanup_demo && mkdir -p "$DEMO_TMP/bin" "$DEMO_TMP/tmux" "$DEMO_TMP/config" "$DEMO_TMP/cache"'
Enter
Type 'make build >/dev/null'
Enter
Sleep 2.5s

Type "cat <<'EOF' > /tmp/nohitl_vhs_demo/bin/codex"
Enter
Type '#!/usr/bin/env bash'
Enter
Type 'set -euo pipefail'
Enter
Type 'out_file=""'
Enter
Type 'while [ "$#" -gt 0 ]; do'
Enter
Type '  case "$1" in'
Enter
Type '    -o) out_file="$2"; shift 2 ;;'
Enter
Type '    --sandbox|--color|-m|--output-schema) shift 2 ;;'
Enter
Type '    *) shift ;;'
Enter
Type '  esac'
Enter
Type 'done'
Enter
Type 'sleep 0.45'
Enter
Type 'printf "{\"decision\":\"SAFE\",\"reason\":\"Read-only root filesystem usage check\"}\n" > "$out_file"'
Enter
Type 'EOF'
Enter
Type 'chmod +x /tmp/nohitl_vhs_demo/bin/codex'
Enter

Type "cat <<'EOF' > /tmp/nohitl_vhs_demo/right_shell.sh"
Enter
Type '#!/usr/bin/env bash'
Enter
Type 'unset TMUX'
Enter
Type 'export DEMO_TMP="/tmp/nohitl_vhs_demo"'
Enter
Type 'export TMUX_TMPDIR="$DEMO_TMP/tmux"'
Enter
Type 'export XDG_CONFIG_HOME="$DEMO_TMP/config"'
Enter
Type 'export XDG_CACHE_HOME="$DEMO_TMP/cache"'
Enter
Type 'export PATH="$DEMO_TMP/bin:$PWD/bin:$PATH"'
Enter
Type 'export PS1="$ "'
Enter
Type 'clear'
Enter
Type 'exec bash --norc --noprofile'
Enter
Type 'EOF'
Enter
Type 'chmod +x /tmp/nohitl_vhs_demo/right_shell.sh'
Enter

Type "cat <<'EOF' > /tmp/nohitl_vhs_demo/driver.sh"
Enter
Type '#!/usr/bin/env bash'
Enter
Type 'set -u'
Enter
Type 'rule=$(printf "%0.s\342\224\200" {1..54})'
Enter
Type 'history_log=""'
Enter
Type 'render_header() {'
Enter
Type '  clear'
Enter
Type '  printf "\033[1;36m\342\227\217 agy\033[0m \033[2m\302\267 ~/NoHITL (main)\033[0m\n"'
Enter
Type '  printf "\033[1m>\033[0m Run checks, grep Classify, push feat/rules, clean app\n"'
Enter
Type '  if [ -n "$history_log" ]; then'
Enter
Type '    printf "\n%b" "$history_log"'
Enter
Type '  fi'
Enter
Type '}'
Enter
Type 'show_standard_prompt() {'
Enter
Type '  local cmd="$1"'
Enter
Type '  render_header'
Enter
Type '  printf "\n\033[1mCommand\033[0m\n"'
Enter
Type '  printf "%s\n\n" "$rule"'
Enter
Type '  printf "Requesting permission for:\n"'
Enter
Type '  printf "   \033[1;33m%s\033[0m\n\n" "$cmd"'
Enter
Type '  printf "Run this command?\n"'
Enter
Type '  printf "\033[1;32m> 1. Yes, run command\033[0m\n"'
Enter
Type '  printf "  2. Yes, and always allow in this conversation\n"'
Enter
Type '  printf "  4. No, cancel\n\n"'
Enter
Type '  printf "\033[2m  \342\206\221/\342\206\223 Navigate \302\267 tab Amend \302\267 ctrl+g edit/expand\033[0m\n"'
Enter
Type '  printf "\033[2mesc to cancel            accept-edits \302\267 Gemini 4 Neon\033[0m\n"'
Enter
Type '}'
Enter
Type 'show_swarm_prompt() {'
Enter
Type '  local worker="$1" cmd="$2"'
Enter
Type '  render_header'
Enter
Type '  printf "\n \033[33m\342\224\203\033[0m \033[1mworker\033[0m needs approval for \033[1mBash\033[0m\n"'
Enter
Type '  printf " \033[33m\342\224\203\033[0m \033[2m%s\033[0m\n" "$rule"'
Enter
Type '  printf " \033[33m\342\224\203\033[0m\n"'
Enter
Type '  printf " \033[33m\342\224\203\033[0m \033[1;36m\342\227\217\033[0m Bash(\033[1;33m%s\033[0m)\n" "$cmd"'
Enter
Type '  printf " \033[33m\342\224\203\033[0m\n"'
Enter
Type '  printf " \033[33m\342\224\203\033[0m \033[1;32mctrl+k approve\033[0m \033[2m\302\267 alt+j manage\033[0m\n"'
Enter
Type '  printf "\033[2m%s\033[0m\n" "$rule"'
Enter
Type '  printf ">\n"'
Enter
Type '  printf "\033[2m%s\033[0m\n" "$rule"'
Enter
Type '  printf "  \033[33m\342\227\217\033[0m Agent(worker: Swarm Worker (%s))  \033[1;33mBlocked\033[0m\n" "$worker"'
Enter
Type '  printf "\033[2m? for shortcuts          accept-edits \302\267 Gemini 4 Neon\033[0m\n"'
Enter
Type '}'
Enter
Type 'append_bash_done() {'
Enter
Type '  local cmd="$1" out="$2"'
Enter
Type '  history_log="${history_log}\033[1;32m\342\227\217\033[0m \033[1mBash\033[0m(${cmd})\n  \033[2m\342\216\277  ${out}\033[0m\n"'
Enter
Type '  render_header'
Enter
Type '}'
Enter
Type 'render_header'
Enter
Type 'printf "\n\033[2mRunning workspace checks...\033[0m\n"'
Enter
Type 'while ! env -u TMUX tmux -S "/tmp/nohitl_vhs_demo/ui.sock" capture-pane -p -t ui:0.1 2>/dev/null | grep -q "CONNECTED"; do sleep 0.06; done'
Enter
Type 'sleep 1.3'
Enter
Type 'show_standard_prompt "git status && go test ./..."'
Enter
Type 'if IFS= read -r -t 25 _; then'
Enter
Type '  append_bash_done "git status && go test ./..." "On branch main \302\267 ok  ./... (0.24s)"'
Enter
Type 'fi'
Enter
Type 'sleep 2.5'
Enter
Type `show_standard_prompt "df -h / | awk 'NR==2'"`
Enter
Type 'if IFS= read -r -t 25 _; then'
Enter
Type `  append_bash_done "df -h / | awk 'NR==2'" "/dev/nvme0n1p2  468G  142G  303G  32% /"`
Enter
Type 'fi'
Enter
Type 'sleep 2.6'
Enter
Type `show_standard_prompt "df -h / | awk 'NR==2'"`
Enter
Type 'if IFS= read -r -t 25 _; then'
Enter
Type `  append_bash_done "df -h / | awk 'NR==2'" "/dev/nvme0n1p2  468G  142G  303G  32% /"`
Enter
Type 'fi'
Enter
Type 'sleep 2.3'
Enter
Type 'while IFS= read -rsn1 -t 0.01 _; do :; done'
Enter
Type 'show_swarm_prompt "search-1" "git grep -n \"Classify\" internal/"'
Enter
Type 'ctrl_k=$(printf "\013")'
Enter
Type 'while IFS= read -rsn1 -t 25 key; do'
Enter
Type '  if [ "$key" = "$ctrl_k" ]; then'
Enter
Type '    history_log="${history_log}\033[1;32m\342\227\217\033[0m \033[1mSubagent(search-1)\033[0m \302\267 Bash(git grep -n \"Classify\" internal/)\n  \033[2m\342\216\277  internal/classifier/classifier.go:118: Classify(...)\033[0m\n"'
Enter
Type '    render_header'
Enter
Type '    break'
Enter
Type '  fi'
Enter
Type 'done'
Enter
Type 'sleep 2.7'
Enter
Type 'show_standard_prompt "git push origin feat/rules"'
Enter
Type 'if IFS= read -r -t 25 _; then'
Enter
Type '  append_bash_done "git push origin feat/rules" "* [new branch]  feat/rules -> origin/feat/rules"'
Enter
Type 'fi'
Enter
Type 'sleep 2.6'
Enter
Type 'show_standard_prompt "sudo rm -rf /var/lib/app"'
Enter
Type 'IFS= read -r -t 30 _ || true'
Enter
Type 'EOF'
Enter
Type 'chmod +x /tmp/nohitl_vhs_demo/driver.sh'
Enter
Sleep 400ms

Type 'env -u TMUX TMUX_TMPDIR="$DEMO_TMP/tmux" tmux -f /dev/null new-session -d -x 68 -y 30 -s dev -n agy "/tmp/nohitl_vhs_demo/driver.sh"'
Enter
Type 'env -u TMUX TMUX_TMPDIR="$DEMO_TMP/tmux" tmux set-option -g bell-action none \; set-option -g visual-bell off \; set-option -g status-style "bg=#161b22,fg=#8b949e" \; set-option -g status-left "#[fg=#3fb950,bold] [dev] " \; set-option -g status-left-length 16 \; set-option -g window-status-current-format "#[fg=#58a6ff,bold]0:agy*" \; set-option -g status-right "#[fg=#8b949e]dev:0.0 (1 pane) "'
Enter
Type 'env -u TMUX tmux -f /dev/null -S "$DEMO_TMP/ui.sock" new-session -d -x "$(tput cols)" -y "$(tput lines)" -s ui "env -u TMUX TMUX_TMPDIR=/tmp/nohitl_vhs_demo/tmux tmux attach -t dev"'
Enter
Type 'env -u TMUX tmux -S "$DEMO_TMP/ui.sock" set-option -g bell-action none \; set-option -g visual-bell off \; set-option -g status off \; set-option -g pane-border-status top \; set-option -g pane-border-style "fg=#30363d" \; set-option -g pane-active-border-style "fg=#58a6ff" \; set-option -g pane-border-format "#{?pane_active,#[fg=#58a6ff#,bold],#[fg=#8b949e]}#{@label}#[default]"'
Enter
Type 'env -u TMUX tmux -S "$DEMO_TMP/ui.sock" split-window -h -l 104 -t ui:0.0 "/tmp/nohitl_vhs_demo/right_shell.sh"'
Enter
Type 'env -u TMUX tmux -S "$DEMO_TMP/ui.sock" set-option -p -t ui:0.0 @label " Terminal 1 — tmux session: dev (agy) " \; set-option -p -t ui:0.1 @label " Terminal 2 — nohitl -s dev "'
Enter
Sleep 500ms
Type 'env -u TMUX tmux -S "$DEMO_TMP/ui.sock" attach -t ui'
Enter
Sleep 700ms
Set TypingSpeed 55ms
Show

Sleep 450ms
Type "nohitl -s dev"
Sleep 300ms
Enter

Sleep 15.6s
Type "a"
Sleep 4.8s
Type "a"
Sleep 4.4s

Hide
Set TypingSpeed 2ms
Type "q"
Sleep 200ms
Ctrl+B
Sleep 100ms
Type "d"
Sleep 250ms
Type "cleanup_demo"
Enter
Sleep 300ms
