# Hub contract fixtures

`dibs-repos.json` and `whoami.json` are the recorded responses of the hub's
`GET /api/saas/dibs/repos` and `GET /api/saas/whoami` (producer:
hivecommons/hive, `src/pkg/hub/saas.go`). fakehub serves the repos fixture, and
`contract_test.go` decodes both through Dibs' real hub clients, failing on
unknown keys and on a missing `repoID`, `hiveID` or `owner`. `description` and
`contributeURL` are optional because the hub omits them when empty.

Both files are recorded from a real hub, built from hivecommons/hive at
`85c3224866d1c2e998f1db249c463041d8966943` and seeded with placeholder users
and hives, so they hold no real user, email, avatar or hive names. Do not edit
them by hand. To re-record against a newer hub:

```sh
HIVE_SRC=<hivecommons/hive checkout> hack/record-hub-fixtures-local.sh
```

then update the commit above with the one the script prints. The seed data is
in that script. `hack/record-hub-fixtures.sh` does the recording itself and
also works against a deployed hub, but that output must be anonymised before it
is committed.
