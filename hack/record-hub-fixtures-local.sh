#!/usr/bin/env bash
# Record the hub contract fixtures from a real hub built from source, with
# placeholder data only: no hub login needed and nothing to anonymise.
#   HIVE_SRC=<hivecommons/hive checkout> hack/record-hub-fixtures-local.sh
# Set HIVE_BIN to an already built hive binary to skip the build.
#
# The hub keeps its state under a fixed /data, so it runs in a bubblewrap
# sandbox with a throwaway /data, an empty environment and no network. The
# recording itself is done by record-hub-fixtures.sh, inside that sandbox.
# Needs bwrap, openssl 3, curl, jq and the Go toolchain.
set -euo pipefail
: "${HIVE_SRC:?set HIVE_SRC to a hivecommons/hive checkout}"
hack="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

if [ -z "${HIVE_BIN:-}" ]; then
  HIVE_BIN="$work/hive"
  (cd "$HIVE_SRC/src" && go build -o "$HIVE_BIN" ./cmd/hive)
fi

# Two hives: one owned by the session user, stored under the provider-prefixed
# identity so the recording shows the hub normalising it to the whoami
# username, and one owned by somebody else with no name or public URL, so the
# recording shows which keys the hub omits.
mkdir -p "$work"/data/saas/{users,hives/hive-ks,hives/hive-example}
cat > "$work/data/saas/users/dev.json" <<'JSON'
{"github_username": "dev", "display_name": "Dev", "email": "dev@example.com", "hives": {"hive-ks": "owner"}}
JSON
cat > "$work/data/saas/hives/hive-ks/meta.json" <<'JSON'
{"id": "hive-ks", "owner": "github:dev", "project_name": "Multi-cluster configuration management",
 "org": "kubestellar", "primary_repo": "kubestellar", "repos": ["kubestellar", "dibs"],
 "status": "active", "is_public": true, "vanity_url": "https://hive-ks.example.com"}
JSON
cat > "$work/data/saas/hives/hive-example/meta.json" <<'JSON'
{"id": "hive-example", "owner": "someone-else", "org": "example-org", "primary_repo": "widgets",
 "status": "active", "is_public": true}
JSON
# The hub only publishes a contributeURL whose host resolves to a public
# address. Nothing ever connects to it: the sandbox has no network.
printf '127.0.0.1 localhost\n1.1.1.1 hive-ks.example.com\n' > "$work/hosts"

# Mint a session for the placeholder user with the throwaway hub's own secret
# (hive: mintHubUserCookieValueV3 in src/pkg/hub/hub_cookie.go).
b64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }
secret="$(openssl rand -hex 32)"
seed="$(printf %s hive-session-ed25519-v1 | openssl dgst -sha256 -hmac "$secret" -r | cut -d' ' -f1)"
now="$(date +%s)"
printf '{"u":"dev","iat":%d,"exp":%d,"sid":"%s"}' "$now" "$((now + 600))" "$(openssl rand -hex 16)" |
  b64url > "$work/body"
# An Ed25519 PKCS#8 key is this fixed DER prefix followed by the 32-byte seed.
printf '%b' "$(printf %s "302e020100300506032b657004220420$seed" | sed 's/../\\x&/g')" > "$work/key.der"
session="$(cat "$work/body").v3.$(openssl pkeyutl -sign -rawin -keyform DER -inkey "$work/key.der" -in "$work/body" | b64url)"

# shellcheck disable=SC2016 # expanded inside the sandbox
bwrap --unshare-all --die-with-parent --clearenv \
  --ro-bind /usr /usr --ro-bind /etc /etc --ro-bind "$work/hosts" /etc/hosts \
  --ro-bind-try /bin /bin --ro-bind-try /sbin /sbin \
  --ro-bind-try /lib /lib --ro-bind-try /lib64 /lib64 \
  --ro-bind /proc /proc --dev /dev --tmpfs /tmp \
  --bind "$work/data" /data --ro-bind "$HIVE_BIN" /hive --bind "$hack" /hack \
  --setenv PATH /usr/bin:/bin --setenv HOME /tmp \
  --setenv HIVE_MODE hub --setenv HIVE_HUB_PORT 9998 --setenv HIVE_HUB_SECRET "$secret" \
  --setenv HUB_URL http://127.0.0.1:9998 --setenv SESSION "$session" \
  bash -euc '
    /hive > /tmp/hub.log 2>&1 &
    for _ in $(seq 60); do
      if curl -fs -o /dev/null "$HUB_URL/api/saas/dibs/repos"; then break; fi
      sleep 0.5
    done
    /hack/record-hub-fixtures.sh || { tail -n 30 /tmp/hub.log >&2; exit 1; }'
echo "recorded from hive $(git -C "$HIVE_SRC" rev-parse HEAD)"
