#!/bin/sh
# Tests scripts/pr-base.sh. Run by make test; needs only sh. Prints "ok"
# lines, exits non-zero on the first failure.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
run=$here/pr-base.sh

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

# 1. No GITHUB_BASE_REF: a push or a local run.
out=$(env -u GITHUB_BASE_REF sh "$run" 2>&1) || fail "no base failed: $out"
echo "ok: passes without GITHUB_BASE_REF"

# 2. An empty one, as GitHub sets on a push.
out=$(GITHUB_BASE_REF= sh "$run" 2>&1) || fail "empty base failed: $out"
echo "ok: passes with an empty GITHUB_BASE_REF"

# 3. A PR to main.
out=$(GITHUB_BASE_REF=main sh "$run" 2>&1) || fail "base main failed: $out"
echo "ok: passes a PR to main"

# 4. A PR stacked on another branch fails and says to retarget.
status=0
out=$(GITHUB_BASE_REF=707-fh-watch sh "$run" 2>&1) || status=$?
[ "$status" = 1 ] || fail "base 707-fh-watch: exit $status, want 1"
case $out in
*"base is 707-fh-watch"*"gh pr edit <number> --base main"*"push a commit"*) ;;
*) fail "message: $out" ;;
esac
echo "ok: fails a PR whose base is not main"
