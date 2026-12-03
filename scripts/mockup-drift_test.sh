#!/bin/sh
# Tests scripts/mockup-drift.sh against small fixture files. Run by make
# test. Prints "ok" lines, exits non-zero on the first failure.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
run=$here/mockup-drift.sh

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# The mockup: CSS inside <style>, one-line declarations, light and dark.
cat >"$tmp/mockup.html" <<'EOF'
<html><style>
:root { --bg: #FFFFFF; --glow: rgba(1,2,3,.30); }
@media (prefers-color-scheme: dark) { :root {
  --bg: #111816; --glow: rgba(4,5,6,.50);
} }
.slist { --gx: 22px; }
@keyframes pulse { to { opacity: 0; } }
</style><script>const css = "@keyframes notcss";</script></html>
EOF

# The app: the same values, formatted by Prettier.
cat >"$tmp/same.css" <<'EOF'
:root {
  --bg: #ffffff;
  --glow: rgba(1, 2, 3, 0.3);
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #111816;
    --glow: rgba(4, 5, 6, 0.5);
  }
}
.slist {
  --gx: 12px;
}
@keyframes pulse {
  to {
    opacity: 0;
  }
}
EOF
: >"$tmp/none.allow"

out=$(sh "$run" "$tmp/mockup.html" "$tmp/same.css" "$tmp/none.allow" 2>&1) || fail "same values, other formatting: $out"
echo "ok: formatting, case and tokens outside :root are ignored"

sed 's/--glow: rgba(4, 5, 6, 0.5)/--glow: rgba(4, 5, 6, 0.6)/' "$tmp/same.css" >"$tmp/dark.css"
if out=$(sh "$run" "$tmp/mockup.html" "$tmp/dark.css" "$tmp/none.allow" 2>&1); then fail "a changed dark value passed"; fi
echo "$out" | grep -q 'mockup-only token dark --glow rgba(4,5,6,.5)' || fail "names the dark token: $out"
echo "$out" | grep -q 'app-only token dark --glow rgba(4,5,6,.6)' || fail "names the app value: $out"
echo "ok: a changed dark value fails and names both sides"

{ cat "$tmp/same.css"; echo ':root { --code-a: #123456; }'; echo '@keyframes fl-in { to { opacity: 1; } }'; } >"$tmp/extra.css"
if sh "$run" "$tmp/mockup.html" "$tmp/extra.css" "$tmp/none.allow" >/dev/null 2>&1; then fail "app-only token and keyframes passed"; fi
printf '%s\n' '# comment' 'app-only token --code-* #1 why' 'app-only keyframes fl-in #2 why' >"$tmp/extra.allow"
out=$(sh "$run" "$tmp/mockup.html" "$tmp/extra.css" "$tmp/extra.allow" 2>&1) || fail "allowed differences: $out"
echo "ok: allow lines cover a token prefix and a keyframes name"

if out=$(sh "$run" "$tmp/mockup.html" "$tmp/same.css" "$tmp/extra.allow" 2>&1); then fail "a stale allow line passed"; fi
echo "$out" | grep -q 'no longer needed: app-only keyframes fl-in' || fail "names the stale line: $out"
echo "ok: an allow line that matches nothing fails"
