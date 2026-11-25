#!/bin/sh
set -u

notify_url="${TERM_SHARE_URL:-http://127.0.0.1:7681}/api/notify"
token="${TERM_SHARE_TOKEN:-}"

if [ -z "$token" ]; then
  token_file="${XDG_CONFIG_HOME:-$HOME/.config}/term-share/token"
  if [ -r "$token_file" ]; then
    token=$(cat "$token_file")
  fi
fi

[ -n "$token" ] || exit 0
command -v python3 >/dev/null 2>&1 || exit 0
command -v curl >/dev/null 2>&1 || exit 0

payload=$(python3 -c '
import json, os, sys

try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(0)

event = data.get("hook_event_name") or ""
cwd = (data.get("cwd") or "").rstrip("/")
project = os.path.basename(cwd) if cwd else ""

if event == "Stop":
    title = "Claude Code"
    body = "Finished" + (" in " + project if project else "")
elif event == "Notification":
    title = data.get("title") or "Claude Code"
    body = data.get("message") or "Waiting for your input"
else:
    title = "Claude Code"
    body = data.get("message") or ""

body = body.strip()[:2000]
if not body:
    sys.exit(0)

print(json.dumps({"title": title[:120], "body": body}))
' 2>/dev/null) || exit 0

[ -n "$payload" ] || exit 0

curl -sS -o /dev/null -m 3 \
  -H "Authorization: Bearer $token" \
  -H "Content-Type: application/json" \
  --data-binary "$payload" \
  "$notify_url" >/dev/null 2>&1

exit 0
