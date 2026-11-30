#!/bin/sh
# Usage: one-at-a-time.sh NAME COMMAND [ARG...]
#
# Runs COMMAND while holding a lock that every Worktree of this repo shares,
# so only one make check or make stress runs at a time. Several at once on
# one Mac slowed each run several times over (load average above 200, 10
# CPUs), because each starts its own fh and Chromium per Playwright worker
# and a -race Go test run.
#
# The lock is a folder, because mkdir is atomic and macOS has no flock. It
# holds the PID of this script and NAME. A lock whose PID is no longer
# running is stale (its run was killed) and is removed. Two waiters can both
# find the same stale lock; mkdir still lets only one of them in, and the
# other removes the new lock only if it reads the dead PID again.
#
# CI runs one job per machine, so the lock is skipped when CI is set. A
# nested call (make check inside a locked run) is not locked again.
# FH_LOCK_DIR moves the lock, for the test in one-at-a-time_test.sh.
set -eu

name=$1
shift

if [ -n "${CI:-}" ] || [ -n "${FH_LOCK_HELD:-}" ]; then
	exec "$@"
fi

lock=${FH_LOCK_DIR:-$(git rev-parse --git-common-dir)/fh-make.lock}
shown=

while ! mkdir "$lock" 2>/dev/null; do
	pid=$(cat "$lock/pid" 2>/dev/null || true)
	holder=$(cat "$lock/name" 2>/dev/null || true)
	if [ -z "$pid" ]; then
		# The holder is between mkdir and writing its PID, or was killed
		# there: a lock without a PID after a minute is stale.
		if [ -n "$(find "$lock" -maxdepth 0 -mmin +1 2>/dev/null)" ]; then
			echo "removing a stale lock without a pid" >&2
			rm -rf "$lock"
		else
			sleep 1
		fi
		continue
	fi
	if ! kill -0 "$pid" 2>/dev/null; then
		if [ "$(cat "$lock/pid" 2>/dev/null || true)" = "$pid" ]; then
			echo "removing a stale lock of ${holder:-make} (pid $pid)" >&2
			rm -rf "$lock"
		fi
		continue
	fi
	if [ "$shown" != "$pid" ]; then
		echo "waiting for another ${holder:-make} (pid $pid)" >&2
		shown=$pid
	fi
	sleep 2
done

echo "$name" >"$lock/name"
echo $$ >"$lock/pid"
trap 'rm -rf "$lock"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

FH_LOCK_HELD=1 "$@"
