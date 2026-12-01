#!/bin/sh
# Tests hack/pin-bump-approve-runs.sh against a stub gh. CI runs it from
# .github/workflows/ci.yml; it runs under any POSIX sh:
#
#   sh hack/pin-bump-approve-runs-test.sh
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
SCRIPT="$ROOT/hack/pin-bump-approve-runs.sh"
REPO=hivecommons/dibs
SHA=3333333333333333333333333333333333333333
FAILS=0
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

# The stub answers the Nth runs listing with $STUB_STATE/runs.N (or the last
# fixture once they run out), records approvals, and fails them on request.
cat >"$TMP/gh" <<'STUB'
#!/bin/sh
S=$STUB_STATE
printf '%s\n' "$*" >>"$S/calls"
if [ "$2" = -X ]; then
	printf '%s\n' "$4" >>"$S/approved"
	[ -z "${STUB_APPROVE_FAIL:-}" ] || exit 1
	exit 0
fi
n=$(($(cat "$S/count" 2>/dev/null || echo 0) + 1))
echo "$n" >"$S/count"
while [ "$n" -gt 0 ] && [ ! -f "$S/runs.$n" ]; do n=$((n - 1)); done
[ "$n" -eq 0 ] || cat "$S/runs.$n"
STUB
chmod +x "$TMP/gh"

# row <id> <conclusion> <name>
row() { printf '%s\t%s\t%s\n' "$1" "$2" "$3"; }

# setup <case>: fresh stub state; returns the state dir in $STATE
setup() {
	STATE="$TMP/$1"
	mkdir -p "$STATE"
}

# run_case: runs the script against $STATE; sets RC and OUT
run_case() {
	RC=0
	OUT=$(STUB_STATE=$STATE GH="$TMP/gh" ATTEMPTS=${ATTEMPTS:-5} INTERVAL=0 \
		sh "$SCRIPT" "$REPO" "$SHA" 2>&1) || RC=$?
}

check() {
	if [ "$2" = "$3" ]; then
		echo "ok   - $1"
	else
		echo "FAIL - $1: want [$3], got [$2]"
		echo "$OUT" | sed 's/^/       /'
		FAILS=$((FAILS + 1))
	fi
}

approvals() { cat "$STATE/approved" 2>/dev/null | tr '\n' ' ' | sed 's/ $//'; }

# 1. Runs appear late and are held; each held run is approved exactly once,
#    the listing is scoped to the pushed head, and the script succeeds once
#    the approved runs are running.
setup late-held
: >"$STATE/runs.1"
{ row 11 action_required CI; row 12 action_required Docker; row 13 action_required "Go Security"; row 14 action_required "FOSSA license scan"; } >"$STATE/runs.2"
{ row 11 action_required CI; row 12 none Docker; row 13 none "Go Security"; row 14 none "FOSSA license scan"; } >"$STATE/runs.3"
{ row 11 none CI; row 12 none Docker; row 13 none "Go Security"; row 14 none "FOSSA license scan"; } >"$STATE/runs.4"
run_case
check "late held runs: exit 0" "$RC" 0
check "late held runs: each approved once" "$(approvals)" \
	"repos/$REPO/actions/runs/11/approve repos/$REPO/actions/runs/12/approve repos/$REPO/actions/runs/13/approve repos/$REPO/actions/runs/14/approve"
check "late held runs: listing scoped to head and pull_request" \
	"$(grep -c "head_sha=$SHA&event=pull_request" "$STATE/calls")" 4

# 2. Nothing held (App path or already approved): no approvals, exit 0.
setup none-held
{ row 21 success CI; row 22 none Docker; row 23 success "Go Security"; } >"$STATE/runs.1"
run_case
check "nothing held: exit 0" "$RC" 0
check "nothing held: no approvals" "$(approvals)" ""

# 3. Approval refused (token lacks actions: write): fail loudly, stop at once.
setup approve-fails
{ row 31 action_required CI; row 32 action_required Docker; row 33 action_required "Go Security"; } >"$STATE/runs.1"
RC=0
OUT=$(STUB_STATE=$STATE STUB_APPROVE_FAIL=1 GH="$TMP/gh" ATTEMPTS=5 INTERVAL=0 \
	sh "$SCRIPT" "$REPO" "$SHA" 2>&1) || RC=$?
check "approval refused: exit 1" "$RC" 1
check "approval refused: stops after first" "$(approvals)" "repos/$REPO/actions/runs/31/approve"
check "approval refused: error annotation" "$(echo "$OUT" | grep -c '^::error::could not approve run 31')" 1

# 4. A required workflow never gets a run: fail after the polling budget.
setup missing
{ row 41 none CI; row 42 none Docker; } >"$STATE/runs.1"
ATTEMPTS=3
run_case
unset ATTEMPTS
check "missing workflow: exit 1" "$RC" 1
check "missing workflow: polled the full budget" "$(cat "$STATE/count")" 3
check "missing workflow: names it" "$(echo "$OUT" | grep -c 'missing \[Go Security\]')" 1

# 5. A failed listing (5xx, rate limit) uses the polling budget, not the step.
setup transient
{ row 51 none CI; row 52 none Docker; row 53 none "Go Security"; } >"$STATE/runs.2"
cat >"$TMP/gh-flaky" <<'STUB'
#!/bin/sh
S=$STUB_STATE
if [ ! -f "$S/failed-once" ]; then
	: >"$S/failed-once"
	echo 1 >"$S/count"
	exit 1
fi
exec "$STUB_REAL_GH" "$@"
STUB
chmod +x "$TMP/gh-flaky"
RC=0
OUT=$(STUB_STATE=$STATE STUB_REAL_GH="$TMP/gh" GH="$TMP/gh-flaky" ATTEMPTS=5 INTERVAL=0 \
	sh "$SCRIPT" "$REPO" "$SHA" 2>&1) || RC=$?
check "transient listing failure: exit 0" "$RC" 0
check "transient listing failure: warned" "$(echo "$OUT" | grep -c '^::warning::listing runs')" 1

# 6. Bad usage.
RC=0
OUT=$(sh "$SCRIPT" only-one-arg 2>&1) || RC=$?
check "usage: exit 2" "$RC" 2

if [ "$FAILS" -ne 0 ]; then
	echo "$FAILS failure(s)"
	exit 1
fi
echo "all pin-bump approval tests passed"
