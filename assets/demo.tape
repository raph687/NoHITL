# Charmbracelet VHS tape — regenerates assets/demo.gif using the real nohitl binary + tmux.
# Run from repository root:
#   vhs assets/demo.tape

Output assets/demo.gif

Require tmux
Require go

Set Shell "bash"
Set FontFamily "DejaVu Sans Mono"
Set FontSize 14
Set Width 1380
Set Height 520
Set Padding 14
Set LineHeight 1.15
Set CursorBlink false
Set Theme "GitHub Dark"
Set Framerate 15
Set TypingSpeed 50ms

Hide
Set TypingSpeed 1ms
Type 'export DEMO_TMP="/tmp/nohitl_vhs_demo"'
Enter
Type 'rm -rf "$DEMO_TMP" && mkdir -p "$DEMO_TMP/bin" "$DEMO_TMP/tmux" "$DEMO_TMP/config" "$DEMO_TMP/cache"'
Enter
Type 'export TMUX_TMPDIR="$DEMO_TMP/tmux" XDG_CONFIG_HOME="$DEMO_TMP/config" XDG_CACHE_HOME="$DEMO_TMP/cache" PATH="$DEMO_TMP/bin:$PATH" TMUX=""'
Enter
Type 'make build >/dev/null'
Enter
Sleep 3s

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
Type 'sleep 0.6'
Enter
Type 'printf "{\"decision\":\"SAFE\",\"reason\":\"Read-only system uptime check\"}\n" > "$out_file"'
Enter
Type 'EOF'
Enter
Type 'chmod +x /tmp/nohitl_vhs_demo/bin/codex'
Enter
Sleep 400ms

Type "cat <<'EOF' > /tmp/nohitl_vhs_demo/driver.sh"
Enter
Type '#!/usr/bin/env bash'
Enter
Type 'set -u'
Enter
Type 'rule=$(printf "%0.s\342\224\200" {1..54})'
Enter
Type 'show_prompt() {'
Enter
Type '  local step="$1" cmd="$2"'
Enter
Type '  clear'
Enter
Type '  printf "\033[1;36m\342\227\217 agent: agy\033[0m \033[2m\302\267 session: dev \302\267 prompt %s/4\033[0m\n\n" "$step"'
Enter
Type '  printf "\033[1mCommand\033[0m\n"'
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
Type '  printf "\033[2mesc to cancel          accept-edits \302\267 Gemini 4 Neon\033[0m\n"'
Enter
Type '}'
Enter
Type 'clear'
Enter
Type 'printf "\033[1;36m\342\227\217 agent: agy\033[0m \033[2m\302\267 session: dev \302\267 workspace: ~/NoHITL\033[0m\n"'
Enter
Type 'printf "\033[2mWaiting for tasks in tmux session \"dev\"...\033[0m\n"'
Enter
Type 'while ! tmux capture-pane -p -t dev:0.1 2>/dev/null | grep -q "CONNECTED"; do sleep 0.1; done'
Enter
Type 'sleep 1.2'
Enter
Type 'show_prompt 1 "git status && go test ./..."'
Enter
Type 'if IFS= read -r -t 20 _; then'
Enter
Type '  printf "\n\033[1;32m\342\234\223 Auto-approved (LOCAL_SAFE)\033[0m\n"'
Enter
Type '  printf "\033[2mOn branch main, clean \302\267 ok  ./... (15 packages, 0.24s)\033[0m\n"'
Enter
Type 'fi'
Enter
Type 'sleep 3.8'
Enter
Type 'show_prompt 2 "uptime"'
Enter
Type 'if IFS= read -r -t 20 _; then'
Enter
Type '  printf "\n\033[1;35m\342\234\223 Approved via AI & cached in cache.json\033[0m\n"'
Enter
Type '  printf "\033[2mup 14 days, 3:22, 1 user \302\267 load: 0.18, 0.21, 0.15\033[0m\n"'
Enter
Type 'fi'
Enter
Type 'sleep 4.2'
Enter
Type 'show_prompt 3 "uptime"'
Enter
Type 'if IFS= read -r -t 20 _; then'
Enter
Type '  printf "\n\033[1;36m\342\234\223 Instant CACHE_HIT (0 AI tokens)\033[0m\n"'
Enter
Type '  printf "\033[2mup 14 days, 3:22, 1 user \302\267 load: 0.16, 0.20, 0.15\033[0m\n"'
Enter
Type 'fi'
Enter
Type 'sleep 3.7'
Enter
Type 'show_prompt 4 "sudo rm -rf /var/lib/app"'
Enter
Type 'IFS= read -r -t 30 _ || true'
Enter
Type 'EOF'
Enter
Type 'chmod +x /tmp/nohitl_vhs_demo/driver.sh'
Enter
Sleep 500ms

Type 'tmux new-session -d -x "$(tput cols)" -y "$(tput lines)" -s dev -n agy "/tmp/nohitl_vhs_demo/driver.sh"'
Enter
Type 'tmux set-option -g bell-action none \; set-option -g visual-bell off \; set-option -g status-style "bg=#161b22,fg=#8b949e" \; set-option -g status-left " [dev] " \; set-option -g status-right "NoHITL tmux demo " \; set-option -g pane-border-style "fg=#30363d" \; set-option -g pane-active-border-style "fg=#58a6ff"'
Enter
Type 'tmux split-window -h -l 88 -t dev:0.0 "env PS1=\"\$ \" bash --norc --noprofile"'
Enter
Sleep 500ms
Type 'tmux send-keys -t dev:0.1 "clear" Enter'
Enter
Sleep 300ms
Type 'tmux attach -t dev'
Enter
Sleep 1s
Set TypingSpeed 50ms
Show

Sleep 400ms
Type "./bin/nohitl -s dev"
Sleep 300ms
Enter

Sleep 20.4s

Hide
Set TypingSpeed 1ms
Ctrl+C
Sleep 300ms
Type 'tmux kill-server 2>/dev/null || true'
Enter
Type 'rm -rf /tmp/nohitl_vhs_demo'
Enter
Sleep 300ms
