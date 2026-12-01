#!/bin/sh
# Tests scripts/one-at-a-time.sh, the lock make check and make stress take.
# Run by make test; needs only sh. Prints "ok" lines, exits non-zero on the
# first failure.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
run=$here/one-at-a-time.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# CI skips the lock, and so does a run inside a locked make; the test needs it.
CI=
FH_LOCK_HELD=
FH_LOCK_DIR=$tmp/lock
export CI FH_LOCK_HELD FH_LOCK_DIR

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

# A dead PID: a finished child's.
sh -c 'exit 0' &
dead=$!
wait "$dead" || true

# 1. Two runs at once take turns, and the second says whom it waits for.
log=$tmp/order
"$run" "make check" sh -c "echo start-a >>'$log'; sleep 2; echo end-a >>'$log'" 2>"$tmp/a.err" &
a=$!
sleep 0.5
"$run" "make stress" sh -c "echo start-b >>'$log'; echo end-b >>'$log'" 2>"$tmp/b.err" &
b=$!
wait "$a"
wait "$b"
[ "$(tr '\n' ' ' <"$log")" = "start-a end-a start-b end-b " ] || fail "runs overlapped: $(tr '\n' ' ' <"$log")"
grep -q "^waiting for another make check (pid $a)$" "$tmp/b.err" || fail "no waiting line: $(cat "$tmp/b.err")"
[ ! -e "$FH_LOCK_DIR" ] || fail "lock left behind after two runs"
echo "ok: two runs take turns"

# 2. A lock whose PID is dead is removed.
mkdir "$FH_LOCK_DIR"
echo "make check" >"$FH_LOCK_DIR/name"
echo "$dead" >"$FH_LOCK_DIR/pid"
"$run" "make check" true 2>"$tmp/stale.err" || fail "run after a stale lock failed"
grep -q "removing a stale lock of make check (pid $dead)" "$tmp/stale.err" || fail "stale lock not reported: $(cat "$tmp/stale.err")"
echo "ok: a stale lock is removed"

# 3. A lock without a PID, older than a minute, is removed.
mkdir "$FH_LOCK_DIR"
touch -t 202001010000 "$FH_LOCK_DIR"
"$run" "make check" true 2>"$tmp/nopid.err" || fail "run after a lock without a pid failed"
grep -q "removing a stale lock without a pid" "$tmp/nopid.err" || fail "lock without a pid not reported"
echo "ok: a lock without a pid is removed after a minute"

# 4. The command's exit status comes through, and the lock is released.
status=0
"$run" "make check" sh -c 'exit 3' || status=$?
[ "$status" = 3 ] || fail "exit status $status, want 3"
[ ! -e "$FH_LOCK_DIR" ] || fail "lock left behind after a failed run"
echo "ok: exit status passes through"

# 5. With CI set, a held lock doesn't block.
mkdir "$FH_LOCK_DIR"
echo $$ >"$FH_LOCK_DIR/pid"
CI=true "$run" "make check" true || fail "CI run failed"
rm -rf "$FH_LOCK_DIR"
echo "ok: CI skips the lock"
