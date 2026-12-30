#!/usr/bin/env bash
# Re-record the hub contract fixtures from a running hub.
#   HUB_URL=https://hub.example SESSION=<hive_hub_user cookie> hack/record-hub-fixtures.sh
# dibs-repos.json feeds the fakehub binary, main_test.go and contract_test.go;
# whoami.json is decoded only by contract_test.go (fakehub synthesizes its
# whoami response from the cookie). Output is pretty-printed JSON written to
# hack/fakehub/testdata/.
# Every identifying field is rewritten to a placeholder on the way in: whoami's
# username, display_name, email and avatar_url (all four identify the session
# user), and the feed's owner logins, hiveIDs and contributeURL hive hosts.
# TestFixtures_Anonymised fails a recording that bypassed this script. repoID,
# description and the contributeURL path carry public repo content and stay
# verbatim — review the whole diff before committing. The contract test
# (go test ./hack/fakehub) then pins Dibs' clients to the new shape.
set -euo pipefail
: "${HUB_URL:?set HUB_URL}" "${SESSION:?set SESSION to a valid hive_hub_user cookie}"
out="$(cd "$(dirname "$0")" && pwd)/fakehub/testdata"

# -K - reads the header from stdin so the session cookie never appears in
# curl's argv (visible in ps on shared machines).
whoami_raw="$(curl -fsS -K - "$HUB_URL/api/saas/whoami" <<EOF
header = "Cookie: hive_hub_user=$SESSION"
EOF
)"
repos_raw="$(curl -fsS "$HUB_URL/api/saas/dibs/repos")"

# Validate before rewriting anything: the placeholders below must never
# fabricate a field the contract gate checks for (a required key, or the
# byte-identity below), or a recording would paper over hub drift instead of
# failing TestFixtures_KeysMatchHubContract. Abort and report instead.
jq -e 'has("username") and has("display_name") and has("email") and has("avatar_url") and (.username != "")' <<<"$whoami_raw" >/dev/null \
  || { echo "hub whoami is missing a contract key or has an empty username — report it instead of recording" >&2; exit 1; }
jq -e 'all(.[]; (.repoID // "") != "" and (.hiveID // "") != "" and (.owner // "") != "")' <<<"$repos_raw" >/dev/null \
  || { echo "hub feed has an entry missing repoID, hiveID or owner — report it instead of recording" >&2; exit 1; }
# Byte-identity pin on the real values, which only exist here: the hub derives
# the feed owner and the whoami username through the same stable-key
# normalization, so an entry owned by the session user must carry the username
# byte-for-byte (Dibs' own match is case-insensitive). Once owners are
# placeholders, TestFixtures_DecodeThroughClients can only check that this
# script rewrote both sides consistently — the real-value form is enforced
# here, and a divergence aborts the recording before it lands.
session_user="$(jq -r '.username' <<<"$whoami_raw")"
jq -e --arg su "$session_user" 'all(.[]; ((.owner | ascii_downcase) != ($su | ascii_downcase)) or (.owner == $su))' <<<"$repos_raw" >/dev/null \
  || { echo "hub feed has owner(s) equal to the whoami username modulo case but not byte-identical — the shared normalization is broken, report it instead of recording" >&2; exit 1; }

# The real username never reaches the output files; it is kept only to rewrite
# the session user's feed entries to the same "user" placeholder below.
jq '
  .username = "user" |
  .display_name = "Recorded User" |
  .email = "user@example.com" |
  .avatar_url = "https://github.com/user.png"
' <<<"$whoami_raw" > "$out/whoami.json"

# Owners are real GitHub logins and hiveIDs name real hives: entries the
# session user owns become "user" (whoami's placeholder), every other owner
# owner-<n> and every hive hive-<n>, numbered per distinct value so distinct
# owners and hives stay distinct. contributeURL embeds the hive's base URL,
# so a non-empty one moves to the matching placeholder hive host.
jq --arg su "$session_user" '
  (map(.owner) | unique) as $owners |
  (map(.hiveID) | unique) as $hives |
  map(
    .owner as $o | .hiveID as $h |
    .owner = (if $o == $su then "user" else "owner-\(($owners | index($o)) + 1)" end) |
    .hiveID = "hive-\(($hives | index($h)) + 1)" |
    (if .contributeURL then .contributeURL = "https://hive-\(($hives | index($h)) + 1).example.com/contribute" else . end)
  )
' <<<"$repos_raw" > "$out/dibs-repos.json"
echo "recorded anonymised fixtures in $out"
