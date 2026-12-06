#!/bin/sh
# Usage: side-by-side.sh NAME=COMMAND [NAME=COMMAND...]
#
# Runs every COMMAND at the same time, each through sh -c, and exits 0 only
# if all of them did. make check uses it for its parts (lint, test, e2e),
# which do not depend on each other (#522).
#
# Each command's output goes to a file and is printed whole when the command
# ends, under a "== NAME: ok|FAILED (N s)" line, so the lines of two parts
# never mix. make -j can't do that on macOS, whose GNU make 3.81 has no
# --output-sync. A failed part doesn't stop the others: one run names every
# part that fails, on its last line.
set -eu

[ $# -gt 0 ] || { echo "usage: side-by-side.sh NAME=COMMAND..." >&2; exit 2; }

# Checked before anything starts, so a typo doesn't leave parts running.
for arg in "$@"; do
	case $arg in
	[A-Za-z0-9]*=?*) ;;
	*) echo "side-by-side.sh: not NAME=COMMAND: $arg" >&2; exit 2 ;;
	esac
done

tmp=$(mktemp -d)
pids=
# A killed run takes its parts with it: each runs in the background and
# would go on holding the CPU that the next make check needs.
stop() {
	trap - EXIT INT TERM
	for p in $pids; do
		pkill -P "$p" 2>/dev/null || true
		kill "$p" 2>/dev/null || true
	done
	rm -rf "$tmp"
}
trap 'stop; exit 130' INT TERM
trap stop EXIT

names=
for arg in "$@"; do
	name=${arg%%=*}
	cmd=${arg#*=}
	names="$names $name"
	(
		start=$(date +%s)
		status=0
		sh -c "$cmd" >"$tmp/$name.out" 2>&1 || status=$?
		echo "$(($(date +%s) - start))" >"$tmp/$name.secs"
		# Written last, and by rename: the reader takes it as "this part ended".
		echo "$status" >"$tmp/$name.tmp"
		mv "$tmp/$name.tmp" "$tmp/$name.status"
	) &
	pids="$pids $!"
done
echo "side by side:$names"

failed=
left=$names
while [ -n "$left" ]; do
	still=
	for name in $left; do
		if [ ! -e "$tmp/$name.status" ]; then
			still="$still $name"
			continue
		fi
		status=$(cat "$tmp/$name.status")
		secs=$(cat "$tmp/$name.secs")
		if [ "$status" = 0 ]; then
			echo "== $name: ok ($secs s)"
		else
			echo "== $name: FAILED with exit $status ($secs s)"
			failed="$failed $name"
		fi
		cat "$tmp/$name.out"
	done
	left=$still
	[ -z "$left" ] || sleep 1
done

if [ -n "$failed" ]; then
	echo "failed:$failed"
	exit 1
fi
echo "all ok:$names"
