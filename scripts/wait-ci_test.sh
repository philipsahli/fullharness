#!/bin/sh
# Tests scripts/wait-ci.sh with a fake gh on PATH that replays canned
# answers, one per poll. Run by make test; needs sh and jq (gh applies the
# script's --jq query itself, the fake hands it to jq). Prints "ok" lines,
# exits non-zero on the first failure.
#
# No test waits for a time: the interval is 0, and a limit is either 0 (it
# passes on the first poll) or the default (it never passes here).
set -eu

here=$(cd "$(dirname "$0")" && pwd)
run=$here/wait-ci.sh
ci_yml=$here/../.github/workflows/ci.yml

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

if ! command -v jq >/dev/null 2>&1; then
	# CI must never skip: its runners have jq.
	[ -z "${CI:-}" ] || fail "jq not found"
	echo "skip: wait-ci_test.sh needs jq"
	exit 0
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# The fake gh. Poll N gets the file $FAKE_GH/N: N.json is an answer, N.err
# is a failed call, N.empty is exit 0 without output. After the last file,
# the last one repeats.
mkdir "$tmp/bin"
cat >"$tmp/bin/gh" <<'FAKE'
#!/bin/sh
n=$(($(cat "$FAKE_GH/count" 2>/dev/null || echo 0) + 1))
echo "$n" >"$FAKE_GH/count"
query=
while [ $# -gt 0 ]; do
	[ "$1" != --jq ] || query=$2
	shift
done
while [ "$n" -gt 1 ] && ! ls "$FAKE_GH/$n".* >/dev/null 2>&1; do
	n=$((n - 1))
done
if [ -e "$FAKE_GH/$n.err" ]; then
	cat "$FAKE_GH/$n.err" >&2
	exit 1
fi
[ ! -e "$FAKE_GH/$n.empty" ] || exit 0
jq -r "$query" "$FAKE_GH/$n.json"
FAKE
chmod +x "$tmp/bin/gh"
PATH=$tmp/bin:$PATH
WAIT_CI_INTERVAL=0
export PATH WAIT_CI_INTERVAL
unset WAIT_CI_NO_CHECK_LIMIT WAIT_CI_TIME_LIMIT WAIT_CI_GH_FAILURES

A=aaaaaaa1111111111111111111111111111111aa
B=bbbbbbb2222222222222222222222222222222bb

# new_case starts a test: an empty folder of answers.
new_case() {
	FAKE_GH=$tmp/case-$1
	export FAKE_GH
	mkdir "$FAKE_GH"
	poll=0
}

# check NAME STATUS CONCLUSION [RUN-ID [STARTED-AT]] prints one check run
# in the shape gh gives it (read from PR 411 of this repo).
check() {
	printf '{"__typename":"CheckRun","name":"%s","status":"%s","conclusion":"%s","startedAt":"%s","detailsUrl":"https://github.com/o/r/actions/runs/%s/job/1","workflowName":"CI"}' \
		"$1" "$2" "$3" "${5:-2026-01-01T00:00:00Z}" "${4:-100}"
}

# answer STATE HEAD MERGEABLE MERGE-STATE [CHECK...] adds the next poll's answer.
answer() {
	poll=$((poll + 1))
	state=$1 oid=$2 mergeable=$3 merge_state=$4
	shift 4
	checks=
	for c in "$@"; do
		checks="${checks:+$checks,}$c"
	done
	printf '{"state":"%s","headRefOid":"%s","commits":[{"oid":"old"},{"oid":"%s"}],"mergeable":"%s","mergeStateStatus":"%s","statusCheckRollup":[%s]}\n' \
		"$state" "$oid" "$oid" "$mergeable" "$merge_state" "$checks" >"$FAKE_GH/$poll.json"
}

gh_error() {
	poll=$((poll + 1))
	echo "HTTP 503: Service Unavailable (https://api.github.com/graphql)" >"$FAKE_GH/$poll.err"
}

gh_empty() {
	poll=$((poll + 1))
	: >"$FAKE_GH/$poll.empty"
}

# wait_ci WANT [VAR=VALUE...] runs the script for PR 7 and checks its exit
# code. stdout is in $tmp/out, stderr in $tmp/err. The variables go through
# env: sh keeps VAR=VALUE in front of a function call for the tests after it.
wait_ci() {
	want=$1
	shift
	status=0
	env "$@" "$run" 7 >"$tmp/out" 2>"$tmp/err" || status=$?
	[ "$status" = "$want" ] || fail "exit code $status, want $want: $(cat "$tmp/out" "$tmp/err")"
}

polls() {
	cat "$FAKE_GH/count"
}

out_is() {
	[ "$(cat "$tmp/out")" = "$1" ] || fail "stdout is: $(cat "$tmp/out")"
}

err_is() {
	[ "$(cat "$tmp/err")" = "$1" ] || fail "stderr is: $(cat "$tmp/err")"
}

ubuntu='check (ubuntu-latest)'
macos='check (macos-latest)'

# 1. Both jobs pass. ubuntu alone is not done, and a poll without a change
# prints nothing.
new_case success
answer OPEN $A MERGEABLE BLOCKED
answer OPEN $A MERGEABLE BLOCKED "$(check "$ubuntu" QUEUED "")" "$(check "$macos" IN_PROGRESS "")"
answer OPEN $A MERGEABLE BLOCKED "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" IN_PROGRESS "")"
answer OPEN $A MERGEABLE BLOCKED "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" IN_PROGRESS "")"
answer OPEN $A MERGEABLE CLEAN "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" COMPLETED SUCCESS)"
wait_ci 0
[ "$(polls)" = 5 ] || fail "$(polls) polls, want 5"
out_is "PR 7 at aaaaaaa: waiting for check (ubuntu-latest),check (macos-latest)
check (ubuntu-latest): QUEUED
check (macos-latest): IN_PROGRESS
check (ubuntu-latest): SUCCESS
check (macos-latest): SUCCESS
green: every required job passed on aaaaaaa"
err_is ""
echo "ok: exit 0 when both jobs passed"

# 2. A conflict with main.
new_case conflict
answer OPEN $A CONFLICTING DIRTY
wait_ci 10
err_is "PR 7 conflicts with main: GitHub starts no CI run until the conflict is resolved"
echo "ok: exit 10 on a conflict"

# 3. No check appears within the limit.
new_case no-checks
answer OPEN $A MERGEABLE BLOCKED
wait_ci 11 WAIT_CI_NO_CHECK_LIMIT=0
# The seconds waited are the clock's: a slow runner reports 1s, which failed
# the macOS job once on #410. The number is not what this case is about.
sed 's/ after [0-9][0-9]*s: / after Ns: /' "$tmp/err" >"$tmp/err.n" && mv "$tmp/err.n" "$tmp/err"
err_is "no check for check (ubuntu-latest), check (macos-latest) on aaaaaaa after Ns: CI did not start"
echo "ok: exit 11 when no check appears"

# 4. A job fails: its name and the command that shows its log.
new_case failure
answer OPEN $A MERGEABLE BLOCKED "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" COMPLETED FAILURE 555)"
wait_ci 12
err_is "check (macos-latest) finished with FAILURE, read it with: gh run view 555 --log-failed"
echo "ok: exit 12 when a job failed"

# 5. A closed and a merged PR.
new_case closed
answer CLOSED $A MERGEABLE BLOCKED
wait_ci 13
err_is "PR 7 is closed"
new_case merged
answer MERGED $A UNKNOWN UNKNOWN "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" COMPLETED SUCCESS)"
wait_ci 13
err_is "PR 7 is merged"
echo "ok: exit 13 for a closed or merged PR"

# 6. The time limit.
new_case time-limit
answer OPEN $A MERGEABLE BLOCKED "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" IN_PROGRESS "")"
wait_ci 14 WAIT_CI_TIME_LIMIT=0
err_is "time limit of 0s passed on aaaaaaa, still waiting for check (macos-latest)"
echo "ok: exit 14 after the time limit"

# 7. gh fails and gives an empty answer, then recovers: neither is a result.
new_case gh-recovers
gh_error
gh_empty
answer OPEN $A MERGEABLE CLEAN "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" COMPLETED SUCCESS)"
wait_ci 0 WAIT_CI_GH_FAILURES=3
out_is "gh gave no answer (HTTP 503: Service Unavailable (https://api.github.com/graphql)); retrying
PR 7 at aaaaaaa: waiting for check (ubuntu-latest),check (macos-latest)
check (ubuntu-latest): SUCCESS
check (macos-latest): SUCCESS
green: every required job passed on aaaaaaa"
echo "ok: a failed poll is retried"

# 8. gh keeps failing. The count is of failures in a row: the good answer
# in between starts it again.
new_case gh-gives-up
gh_error
gh_error
answer OPEN $A MERGEABLE BLOCKED "$(check "$ubuntu" IN_PROGRESS "")" "$(check "$macos" IN_PROGRESS "")"
gh_error
gh_empty
gh_empty
wait_ci 15 WAIT_CI_GH_FAILURES=3
[ "$(polls)" = 6 ] || fail "$(polls) polls, want 6"
err_is "gh failed 3 polls in a row: empty answer"
echo "ok: exit 15 after failed polls in a row"

# 9. A push while waiting: the old commit's green jobs do not count.
new_case new-head
answer OPEN $A MERGEABLE BLOCKED "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" IN_PROGRESS "")"
answer OPEN $B UNKNOWN UNKNOWN
answer OPEN $B MERGEABLE BLOCKED "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" IN_PROGRESS "")"
answer OPEN $B MERGEABLE CLEAN "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" COMPLETED SUCCESS)"
wait_ci 0
out_is "PR 7 at aaaaaaa: waiting for check (ubuntu-latest),check (macos-latest)
check (ubuntu-latest): SUCCESS
check (macos-latest): IN_PROGRESS
head commit changed from aaaaaaa to bbbbbbb: starting over
PR 7 at bbbbbbb: waiting for check (ubuntu-latest),check (macos-latest)
check (ubuntu-latest): SUCCESS
check (macos-latest): IN_PROGRESS
check (macos-latest): SUCCESS
green: every required job passed on bbbbbbb"
echo "ok: a new head commit starts over"

# 10. A rollup that belongs to another commit than the head is not a result.
new_case stale-rollup
answer OPEN $A MERGEABLE CLEAN "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" COMPLETED SUCCESS)"
sed "s/{\"oid\":\"$A\"}/{\"oid\":\"$B\"}/" "$FAKE_GH/1.json" >"$FAKE_GH/1.new"
mv "$FAKE_GH/1.new" "$FAKE_GH/1.json"
wait_ci 11 WAIT_CI_NO_CHECK_LIMIT=0
echo "ok: checks of another commit do not count"

# 11. Green but behind main: exit 0, and the last line says so.
new_case behind
answer OPEN $A MERGEABLE BEHIND "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" COMPLETED SUCCESS)"
wait_ci 0
[ "$(sed -n '$p' "$tmp/out")" = "behind main: update the branch before merging" ] || fail "last line: $(sed -n '$p' "$tmp/out")"
echo "ok: exit 0 and a last line when behind main"

# 12. Green while GitHub still works out mergeable: wait for its answer,
# which here is a conflict.
new_case mergeable-unknown
answer OPEN $A UNKNOWN UNKNOWN "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" COMPLETED SUCCESS)"
answer OPEN $A CONFLICTING DIRTY "$(check "$ubuntu" COMPLETED SUCCESS)" "$(check "$macos" COMPLETED SUCCESS)"
wait_ci 10
echo "ok: an unknown mergeable is asked again"

# 13. Two runs of one job on the commit: the one started last counts.
new_case rerun
answer OPEN $A MERGEABLE CLEAN \
	"$(check "$macos" COMPLETED CANCELLED 100 2026-01-01T00:00:00Z)" \
	"$(check "$ubuntu" COMPLETED SUCCESS)" \
	"$(check "$macos" COMPLETED SUCCESS 101 2026-01-01T00:05:00Z)"
wait_ci 0
echo "ok: the latest run of a job counts"

# 14. A re-run that waits for a runner has no start time yet; the finished
# run next to it must not count.
new_case rerun-queued
answer OPEN $A MERGEABLE BLOCKED \
	"$(check "$macos" COMPLETED SUCCESS 100 2026-01-01T00:00:00Z)" \
	"$(check "$ubuntu" COMPLETED SUCCESS)" \
	"$(check "$macos" QUEUED "" 101 0001-01-01T00:00:00Z)"
wait_ci 14 WAIT_CI_TIME_LIMIT=0
err_is "time limit of 0s passed on aaaaaaa, still waiting for check (macos-latest)"
echo "ok: an unfinished run of a job counts before a finished one"

# 15. Wrong usage, and a limit that is no number.
new_case usage
status=0
"$run" abc >/dev/null 2>&1 || status=$?
[ "$status" = 2 ] || fail "exit code $status for a PR number that is no number, want 2"
[ ! -e "$FAKE_GH/count" ] || fail "gh was called for a wrong PR number"
wait_ci 2 WAIT_CI_TIME_LIMIT=5m
[ ! -e "$FAKE_GH/count" ] || fail "gh was called with a limit that is no number"
echo "ok: exit 2 on wrong usage"

# 16. The defaults follow .github/workflows/ci.yml: the required jobs are
# its matrix, and the time limit is the job's timeout plus at least 5
# minutes for a queued runner.
want=$(sed -n 's/^ *os: \[\(.*\)\]$/\1/p' "$ci_yml" | sed 's/, */),check (/g; s/^/check (/; s/$/)/')
grep -qFx "jobs='$want'" "$run" || fail "default jobs differ from the matrix in ci.yml: $want"
timeout=$(sed -n 's/^ *timeout-minutes: *//p' "$ci_yml")
# shellcheck disable=SC2016 # the script's text, not a variable of this test
limit=$(sed -n 's/^time_limit=\${WAIT_CI_TIME_LIMIT:-\([0-9]*\)}$/\1/p' "$run")
[ "$limit" -ge $((timeout * 60 + 300)) ] || fail "default time limit ${limit}s is not ci.yml's timeout of $timeout minutes plus 5 minutes"
echo "ok: defaults match ci.yml"
