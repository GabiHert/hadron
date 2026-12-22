#!/bin/sh
out="$HADRON_TEST_OUT"
: > "$out.argv"
prev=""
for a in "$@"; do
  printf '%s\0' "$a" >> "$out.argv"
  if [ "$prev" = "--mcp-config" ]; then cp "$a" "$out.mcp"; fi
  prev="$a"
done
kind=card
case "$*" in *"You are the planner"*) kind=planner ;; esac
prev=""
for a in "$@"; do
  case "$prev" in --resume|--session-id) echo "$kind $prev $a" >> "$out.history" ;; esac
  prev="$a"
done
env > "$out.env"
pwd > "$out.pwd"
echo started > "$out.started"
rule=────────────────────────────────────────
if [ -n "$HADRON_TEST_BOX_GATE" ]; then
  while [ ! -e "$HADRON_TEST_BOX_GATE" ]; do sleep 0.02; done
  rm -f "$HADRON_TEST_BOX_GATE"
  : > "$out.ready"
fi
if [ -n "$HADRON_TEST_BUSY" ]; then ( while [ -e "$HADRON_TEST_BUSY" ]; do :; done ) & fi
# The prompt as Claude Code 2.1.33x draws it: a rule, the arrow and a no-break space, a rule, the footer.
if [ -z "$HADRON_TEST_SILENT" ]; then printf '%s\n\342\235\257\302\240\n%s\n  Opus 5.5 · ~/Documents/acme\n  \342\217\265\342\217\265 bypass permissions on (shift+tab to cycle)\n' "$rule" "$rule"; fi
while IFS= read -r line; do printf '%s\n' "$line" >> "$out.in"; printf '%s\n' "$line" >> "$out.in.${PWD##*/}"; [ "$line" = "/exit" ] && exit 0; done
