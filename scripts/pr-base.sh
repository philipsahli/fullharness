#!/bin/sh
# Fails a pull request whose base branch is not main. CI runs it, through
# make pr-base, as the first step of the check jobs. GitHub sets
# GITHUB_BASE_REF only on pull_request events, so a push to main and a local
# run pass.
#
# Why: PR #717 was stacked on 707-fh-watch. It merged 8 s after its parent
# #716 squash-merged, so #708's code landed only on the dead branch and had
# to be landed again as #720.
set -eu

base=${GITHUB_BASE_REF:-}
if [ -n "$base" ] && [ "$base" != main ]; then
	echo "This PR's base is $base, not main. Retarget it to main: gh pr edit <number> --base main" >&2
	exit 1
fi
