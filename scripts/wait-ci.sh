#!/bin/sh
# Usage: wait-ci.sh PR-NUMBER
#
# Waits until CI has finished for the head commit of a PR, and exits with a
# code that names the fault when CI cannot finish. Each of these left an
# agent waiting or misled it before this script existed:
#   - GitHub starts no CI run for a PR that conflicts with main, so its
#     check list stays empty for ever;
#   - one "Service Unavailable" from GitHub read as "CI finished, not green";
#   - `gh pr checks --watch` returned before the jobs had finished;
#   - a green PR that is behind main cannot be merged (main's branch
#     protection requires an up-to-date branch).
#
# Exit codes:
#    0  every required job passed on the head commit. The last line is
#       "behind main: update the branch before merging" when that applies;
#       the caller decides whether to update. GitHub reports "behind" only
#       because main's branch protection requires an up-to-date branch.
#       When GitHub still has not said whether the PR can be merged after
#       5 more polls, the last line says that instead.
#    2  wrong usage, or a limit that is not a whole number
#   10  the PR conflicts with main
#   11  a required job did not appear within WAIT_CI_NO_CHECK_LIMIT
#   12  a required job finished with anything other than SUCCESS
#   13  the PR is closed or merged
#   14  WAIT_CI_TIME_LIMIT passed
#   15  gh failed WAIT_CI_GH_FAILURES polls in a row
#
# Progress goes to stdout, one line per change of a job's state. The reason
# for a non-zero exit is one line on stderr.
#
# Environment:
#   WAIT_CI_INTERVAL        seconds between polls (15)
#   WAIT_CI_NO_CHECK_LIMIT  seconds to wait for the required jobs to appear
#                           (180). Counted from when this script first saw
#                           the head commit, because gh does not report when
#                           a commit was pushed.
#   WAIT_CI_TIME_LIMIT      seconds to wait for one head commit (1500: the
#                           job's timeout-minutes of 20, plus 5 minutes for
#                           a queued runner). A push starts it again.
#   WAIT_CI_GH_FAILURES     failed polls in a row before giving up (5)
#
# Other checks than the required jobs are ignored.
set -eu

usage() {
	echo "usage: wait-ci.sh PR-NUMBER" >&2
	exit 2
}

[ $# -eq 1 ] || usage
pr=$1
case $pr in
'' | *[!0-9]*) usage ;;
esac

# The matrix of the job "check" in .github/workflows/ci.yml, split by
# commas; wait-ci_test.sh fails when the two differ.
jobs='check (ubuntu-latest),check (macos-latest)'
interval=${WAIT_CI_INTERVAL:-15}
no_check_limit=${WAIT_CI_NO_CHECK_LIMIT:-180}
time_limit=${WAIT_CI_TIME_LIMIT:-1500}
gh_failures=${WAIT_CI_GH_FAILURES:-5}
# A limit that is no number would make every comparison below fail, and the
# loop would never end.
case $no_check_limit$time_limit$gh_failures in
'' | *[!0-9]*)
	echo "wait-ci.sh: WAIT_CI_NO_CHECK_LIMIT, WAIT_CI_TIME_LIMIT and WAIT_CI_GH_FAILURES must be whole numbers" >&2
	exit 2
	;;
esac

tab=$(printf '\t')
nl='
'

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# One "pr" line, then one "check" line per job name, fields split by tabs.
# - commits[-1].oid is the commit statusCheckRollup belongs to (gh reads the
#   rollup from the PR's last commit). It goes out next to headRefOid so the
#   loop can refuse a rollup of an older commit. With 100 commits or more
#   the list may be cut short, so headRefOid stands in.
# - A commit can hold several runs of one job (a re-run, or a PR that was
#   closed and reopened). A run that has not finished counts before any
#   finished one; among finished runs the one started last counts.
# - An empty field becomes "-", because sh's read joins tabs that follow
#   each other.
query='
def f: if . == null or . == "" then "-" else . end;
(["pr", .state, .headRefOid,
  (if (.commits | length) >= 100 then .headRefOid else (.commits | last | .oid) end),
  .mergeable, .mergeStateStatus] | map(f) | @tsv),
((.statusCheckRollup // [])
  | map({
      name: .name,
      status: .status,
      conclusion: .conclusion,
      started: (.startedAt // ""),
      run: ((.detailsUrl // "") | [match("/actions/runs/([0-9]+)").captures[0].string] | first)
    })
  | group_by(.name)
  | map((map(select(.status != "COMPLETED")) | first) // max_by(.started)) | .[]
  | ["check", .name, .status, .conclusion, .run] | map(f) | @tsv)
'

die() {
	code=$1
	shift
	echo "$*" >&2
	exit "$code"
}

# Prints the fields of the check line of job $1, or nothing.
check_of() {
	printf '%s\n' "$answer" | while IFS=$tab read -r kind name status conclusion run; do
		if [ "$kind" = check ] && [ "$name" = "$1" ]; then
			printf '%s\t%s\t%s\n' "$status" "$conclusion" "$run"
		fi
	done
}

# Prints $shown without the line of job $1.
shown_without() {
	printf '%s\n' "$shown" | while IFS= read -r was; do
		case $was in
		"$1: "*) ;;
		*) printf '%s\n' "$was" ;;
		esac
	done
}

head=
start=0
shown=
fails=0
unknown=0

while :; do
	# A failed call and an empty answer are both no result: GitHub's
	# "Service Unavailable" gave an empty answer with nothing to tell it
	# from a PR without checks.
	answer=$(gh pr view "$pr" \
		--json state,headRefOid,commits,mergeable,mergeStateStatus,statusCheckRollup \
		--jq "$query" 2>"$tmp/err") || answer=
	IFS=$tab read -r kind state oid rollup_oid mergeable merge_state <<EOF
$(printf '%s\n' "$answer" | sed -n 1p)
EOF
	if [ "$kind" != pr ] || [ "${state:--}" = - ] || [ "${oid:--}" = - ]; then
		fails=$((fails + 1))
		why=$(sed -n '$p' "$tmp/err")
		if [ "$fails" -ge "$gh_failures" ]; then
			die 15 "gh failed $fails polls in a row: ${why:-empty answer}"
		fi
		[ "$fails" -gt 1 ] || echo "gh gave no answer (${why:-empty answer}); retrying"
		sleep "$interval"
		continue
	fi
	fails=0

	case $state in
	OPEN) ;;
	MERGED) die 13 "PR $pr is merged" ;;
	*) die 13 "PR $pr is closed" ;;
	esac

	short=$(printf '%.7s' "$oid")
	if [ "$oid" != "$head" ]; then
		if [ -n "$head" ]; then
			echo "head commit changed from $(printf '%.7s' "$head") to $short: starting over"
		fi
		echo "PR $pr at $short: waiting for $jobs"
		head=$oid
		start=$(date +%s)
		shown=
		unknown=0
	fi

	if [ "$mergeable" = CONFLICTING ]; then
		die 10 "PR $pr conflicts with main: GitHub starts no CI run until the conflict is resolved"
	fi

	missing=
	pending=
	failed=
	if [ "$rollup_oid" != "$oid" ]; then
		# The checks in this answer belong to an older commit.
		missing=$jobs
	else
		old_ifs=$IFS
		IFS=,
		for job in $jobs; do
			IFS=$old_ifs
			line=$(check_of "$job")
			if [ -z "$line" ]; then
				missing="${missing:+$missing, }$job"
				continue
			fi
			IFS=$tab read -r status conclusion run <<EOF
$line
EOF
			if [ "$status" = COMPLETED ]; then
				now=$conclusion
			else
				now=$status
			fi
			case "$nl$shown$nl" in
			*"$nl$job: $now$nl"*) ;;
			*)
				echo "$job: $now"
				# Drop the job's earlier state, so a state that comes
				# back (a re-run) is printed again.
				shown=$(shown_without "$job")
				shown="$shown$nl$job: $now"
				;;
			esac
			if [ "$status" != COMPLETED ]; then
				pending="${pending:+$pending, }$job"
			elif [ "$conclusion" != SUCCESS ]; then
				if [ "$run" = - ]; then
					failed="${failed:+$failed; }$job finished with $conclusion"
				else
					failed="${failed:+$failed; }$job finished with $conclusion, read it with: gh run view $run --log-failed"
				fi
			fi
		done
		IFS=$old_ifs
	fi

	[ -z "$failed" ] || die 12 "$failed"

	if [ -z "$missing" ] && [ -z "$pending" ]; then
		# GitHub works out mergeable in the background after a push and
		# answers UNKNOWN until then; a conflict or a branch behind main
		# can hide behind it, so ask a few more times.
		if [ "$mergeable" = UNKNOWN ] && [ "$unknown" -lt 5 ]; then
			unknown=$((unknown + 1))
			sleep "$interval"
			continue
		fi
		echo "green: every required job passed on $short"
		if [ "$mergeable" = UNKNOWN ]; then
			echo "GitHub has not said whether the PR can be merged: check before merging"
		elif [ "$merge_state" = BEHIND ]; then
			echo "behind main: update the branch before merging"
		fi
		exit 0
	fi

	waited=$(($(date +%s) - start))
	if [ -n "$missing" ] && [ "$waited" -ge "$no_check_limit" ]; then
		die 11 "no check for $missing on $short after ${waited}s: CI did not start"
	fi
	if [ "$waited" -ge "$time_limit" ]; then
		die 14 "time limit of ${time_limit}s passed on $short, still waiting for $missing${missing:+${pending:+, }}$pending"
	fi
	sleep "$interval"
done
