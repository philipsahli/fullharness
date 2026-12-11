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
	# A base change fires "edited", which doesn't start CI, and a rerun
	# replays the old GITHUB_BASE_REF: only a new commit checks again.
	echo "This PR's base is $base, not main. Retarget it with gh pr edit <number> --base main, then push a commit (git commit --allow-empty) so CI runs against main." >&2
	exit 1
fi
