#!/bin/sh
# Approve the pull_request workflow runs GitHub holds on a pin-bump head.
#
# pin-bump.yml pushes bot/pin-bump with GITHUB_TOKEN when the App secrets are
# not set. GitHub then creates the PR's pull_request runs but holds them as
# "action_required" (the actor is github-actions[bot]), and runs dispatched on
# the branch do not count toward the PR's required checks (#698). Approving the
# held runs on the exact head the workflow just pushed starts the real checks.
#
# Usage: pin-bump-approve-runs.sh <owner/repo> <head-sha>
# Env:   GH_TOKEN            token with actions: write (the job's GITHUB_TOKEN)
#        REQUIRED_WORKFLOWS  comma-separated workflow names that must run
#        ATTEMPTS, INTERVAL  polling budget (INTERVAL in seconds)
#        GH                  gh binary (tests stub it)
#
# Tests: sh hack/pin-bump-approve-runs-test.sh
set -eu

[ $# -eq 2 ] || { echo "usage: $0 <owner/repo> <head-sha>" >&2; exit 2; }
repo=$1
sha=$2
: "${REQUIRED_WORKFLOWS:=CI,Docker,Go Security}"
: "${ATTEMPTS:=12}"
: "${INTERVAL:=15}"
: "${GH:=gh}"

approved=" "
i=0
while [ "$i" -lt "$ATTEMPTS" ]; do
	i=$((i + 1))
	# "none" keeps the column filled: tab is IFS whitespace, so an empty
	# field would shift the name into the conclusion on read.
	rows=$("$GH" api "repos/${repo}/actions/runs?head_sha=${sha}&event=pull_request&per_page=100" \
		--jq '.workflow_runs[] | [.id, (.conclusion // "none"), .name] | @tsv') || {
		echo "::warning::listing runs on $sha failed (poll $i); retrying"
		rows=
	}
	held=0
	tab=$(printf '\t')
	while IFS="$tab" read -r id conclusion name; do
		[ -n "$id" ] || continue
		[ "$conclusion" = action_required ] || continue
		case "$approved" in *" $id "*) held=$((held + 1)); continue ;; esac
		echo "approving held run $id ($name) on $sha"
		if ! "$GH" api -X POST "repos/${repo}/actions/runs/${id}/approve" >/dev/null; then
			echo "::error::could not approve run $id ($name); a maintainer must approve the held runs on $sha"
			exit 1
		fi
		approved="${approved}${id} "
		held=$((held + 1))
	done <<EOF
$rows
EOF
	missing=
	old_ifs=$IFS
	IFS=,
	for wf in $REQUIRED_WORKFLOWS; do
		printf '%s\n' "$rows" | cut -f3 | grep -qxF "$wf" || missing="${missing}${missing:+, }$wf"
	done
	IFS=$old_ifs
	if [ -z "$missing" ] && [ "$held" -eq 0 ]; then
		echo "pull_request runs for $REQUIRED_WORKFLOWS are running on $sha"
		exit 0
	fi
	if [ "$i" -lt "$ATTEMPTS" ]; then
		sleep "$INTERVAL"
	fi
done
echo "::error::after $ATTEMPTS polls on $sha: missing [${missing}], still held: $held; a maintainer must approve or start the required checks"
exit 1
