#!/bin/sh
# Fails when the app's CSS drifts from the design mockup (ADR 0012: the
# mockup is the style source). Run by make lint. Checks two things:
#
#   tokens:    every custom property in a :root block, light and dark, has
#              the same value on both sides. Formatting is ignored
#              ("rgba(1,2,3,.30)" equals "rgba(1, 2, 3, 0.3)").
#   keyframes: every @keyframes name exists on both sides.
#
# A difference that is known and tracked goes in scripts/mockup-drift.allow,
# one per line with the issue that removes it. An allow line that no longer
# matches a difference also fails, so the list only shrinks.
#
# Usage: mockup-drift.sh [mockup.html] [styles.css] [allow-file]
set -eu

here=$(cd "$(dirname "$0")" && pwd)
mockup=${1:-$here/../docs/design/fh-mockup.html}
css=${2:-$here/../web/src/styles.css}
allow=${3:-$here/mockup-drift.allow}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# CSS only: the mockup's <style> element, or the whole stylesheet.
sed -n '/<style>/,/<\/style>/p' "$mockup" | sed -e 's#.*<style>##' -e 's#</style>.*##' >"$tmp/m.css"
[ -s "$tmp/m.css" ] || cp "$mockup" "$tmp/m.css"
cp "$css" "$tmp/u.css"

# Prints "token <light|dark> <name> <value>" for each custom property inside a
# :root block. Dark means the block sits in @media (prefers-color-scheme: dark).
tokens() {
	awk '
	function emit(s,   t, name, val) {
		while (match(s, /--[A-Za-z0-9_-]+[ \t]*:[^;}]*/)) {
			t = substr(s, RSTART, RLENGTH)
			s = substr(s, RSTART + RLENGTH)
			name = t; sub(/[ \t]*:.*/, "", name)
			val = t; sub(/^[^:]*:/, "", val)
			gsub(/[ \t]/, "", val)
			val = tolower(val)
			gsub(/\(0\./, "(.", val); gsub(/,0\./, ",.", val)
			while (match(val, /\.[0-9]*[1-9]0+([^0-9]|$)/)) {
				# .30 -> .3: drop the trailing zeros of a decimal
				pre = substr(val, 1, RSTART - 1); mid = substr(val, RSTART, RLENGTH)
				post = substr(val, RSTART + RLENGTH)
				tail = ""; if (mid ~ /[^0-9]$/) { tail = substr(mid, length(mid)); mid = substr(mid, 1, length(mid) - 1) }
				sub(/0+$/, "", mid)
				val = pre mid tail post
			}
			print "token", (dark ? "dark" : "light"), name, val
		}
	}
	{
		line = $0
		if (line ~ /prefers-color-scheme:[ \t]*dark/) { dark = 1; darkdepth = depth }
		n = length(line)
		seg = ""
		for (i = 1; i <= n; i++) {
			c = substr(line, i, 1)
			if (c == "{") {
				if (seg ~ /:root[ \t]*$/) { inroot = 1; rootdepth = depth }
				depth++; seg = ""
			} else if (c == "}") {
				if (inroot) emit(seg)
				seg = ""; depth--
				if (inroot && depth == rootdepth) inroot = 0
				if (dark && depth == darkdepth) dark = 0
			} else seg = seg c
		}
		if (inroot) { emit(seg); seg = "" }
	}' "$1" | sort -u
}

keyframes() {
	grep -oE '@keyframes[ \t]+[A-Za-z0-9_-]+' "$1" | awk '{ print "keyframes", $2 }' | sort -u
}

tokens "$tmp/m.css" >"$tmp/m.t"
tokens "$tmp/u.css" >"$tmp/u.t"
keyframes "$tmp/m.css" >"$tmp/m.k"
keyframes "$tmp/u.css" >"$tmp/u.k"

# Each difference as one line: "mockup-only ..." or "app-only ...".
{
	comm -23 "$tmp/m.t" "$tmp/u.t" | sed 's/^/mockup-only /'
	comm -13 "$tmp/m.t" "$tmp/u.t" | sed 's/^/app-only /'
	comm -23 "$tmp/m.k" "$tmp/u.k" | sed 's/^/mockup-only /'
	comm -13 "$tmp/m.k" "$tmp/u.k" | sed 's/^/app-only /'
} | sort >"$tmp/diff"

# An allow line is "<side> <kind> <name> #<issue> <note>"; a token line may
# name a whole prefix with a trailing *, e.g. "app-only token --code-* #123".
touch "$tmp/allow"
[ ! -f "$allow" ] || grep -vE '^[ \t]*(#|$)' "$allow" | awk '{ print $1, $2, $3 }' >"$tmp/allow"

fail=0
while read -r side kind rest; do
	name=$(echo "$rest" | awk '{ print ($1 == "light" || $1 == "dark") ? $2 : $1 }')
	ok=0
	while read -r aside akind aname; do
		[ "$aside" = "$side" ] && [ "$akind" = "$kind" ] || continue
		case $name in $aname) ok=1 ;; esac
	done <"$tmp/allow"
	if [ $ok = 0 ]; then
		echo "mockup-drift: $side $kind $rest" >&2
		fail=1
	fi
done <"$tmp/diff"

while read -r aside akind aname; do
	used=0
	while read -r side kind rest; do
		name=$(echo "$rest" | awk '{ print ($1 == "light" || $1 == "dark") ? $2 : $1 }')
		[ "$aside" = "$side" ] && [ "$akind" = "$kind" ] || continue
		case $name in $aname) used=1 ;; esac
	done <"$tmp/diff"
	if [ $used = 0 ]; then
		echo "mockup-drift: allow line no longer needed: $aside $akind $aname (remove it from $(basename "$allow"))" >&2
		fail=1
	fi
done <"$tmp/allow"

if [ $fail = 1 ]; then
	echo "mockup-drift: docs/design/fh-mockup.html and web/src/styles.css differ (lines above). Change one side to match, or add a line with its issue to scripts/mockup-drift.allow." >&2
	exit 1
fi
echo "mockup-drift: ok"
