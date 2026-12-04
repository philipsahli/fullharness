#!/bin/sh
# Tests scripts/side-by-side.sh, which runs the parts of make check at the
# same time. Run by make test; needs only sh. Prints "ok" lines, exits
# non-zero on the first failure.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
run=$here/side-by-side.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

# 1. The commands overlap: each waits for the file the other writes, so one
# after the other would never end.
"$run" \
	"a=touch '$tmp/a'; while [ ! -e '$tmp/b' ]; do sleep 0.1; done" \
	"b=touch '$tmp/b'; while [ ! -e '$tmp/a' ]; do sleep 0.1; done" \
	>"$tmp/1.out" 2>&1 || fail "two commands that wait for each other failed: $(cat "$tmp/1.out")"
[ "$(tail -1 "$tmp/1.out")" = "all ok: a b" ] || fail "last line: $(tail -1 "$tmp/1.out")"
echo "ok: commands run at the same time"

# 2. One command's lines stay together, under its own heading, and the one
# that ends first prints first.
"$run" \
	"slow=echo s1; sleep 2; echo s2" \
	"fast=echo f1; echo f2 >&2" \
	>"$tmp/2.out" 2>&1 || fail "run failed: $(cat "$tmp/2.out")"
want="side by side: slow fast
== fast: ok
f1
f2
== slow: ok
s1
s2
all ok: slow fast"
got=$(sed 's/ ([0-9]* s)$//' "$tmp/2.out")
[ "$got" = "$want" ] || fail "output mixed or out of order: $got"
echo "ok: each command's output prints whole, first to end first"

# 3. A failure doesn't stop the others; the exit is 1 and the last line names
# every command that failed.
status=0
"$run" "good=echo fine" "bad=echo broke; exit 3" "worse=exit 4" "late=sleep 1; echo done-late" >"$tmp/3.out" 2>&1 || status=$?
[ "$status" = 1 ] || fail "exit status $status, want 1"
grep -q "^== bad: FAILED with exit 3 " "$tmp/3.out" || fail "no FAILED line for bad: $(cat "$tmp/3.out")"
grep -q "^done-late$" "$tmp/3.out" || fail "a command after a failure did not finish"
[ "$(tail -1 "$tmp/3.out")" = "failed: bad worse" ] || fail "last line: $(tail -1 "$tmp/3.out")"
echo "ok: a failure is named and the others still run"

# 4. An argument without NAME= is refused before anything runs.
status=0
"$run" "a=touch '$tmp/ran'" "no-name" >"$tmp/4.out" 2>&1 || status=$?
sleep 0.3
[ "$status" = 2 ] || fail "exit status $status, want 2: $(cat "$tmp/4.out")"
[ ! -e "$tmp/ran" ] || fail "a command ran although an argument was refused"
echo "ok: an argument without a name is refused"
