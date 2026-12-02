# Rollback pair and deployment lane

## Previous release

CI tests every candidate against the **previous published release**: the highest `v0.x.y` tag
that is not newer than `package.json` and is not the commit under test. For a tag build that is
the tag just below; for a pull request or `main` it is the latest release. The KaiCorp CD host
promotes releases one at a time and in order, so this is the release it will be running when it
reaches the candidate.

`scripts/rollback-baseline.py` resolves the tag, its commit, its successful `docker.yml` run and
attempt, and the index digest GHCR serves. Before anything is built it verifies:

- that the run is the exact successful publication of that ref and commit;
- that the attestation was signed by that run, on a GitHub-hosted runner, for that exact digest.

The same digest becomes the OCI `io.kaicorp.tabup.rollback-image` label and the previous half of
the previous → candidate → previous return test on both architectures
(`deploy/rehearsal/rehearsal.sh`). The test uses one synthetic SQLite database and one writer at
a time:

1. The previous release creates two accounts, a group, two expenses and a payment.
2. The candidate opens that database, runs its boot migrations, reads the same totals and writes.
3. The previous release reopens the migrated database, reads everything and writes again.

### Pinning a pair by hand

A reviewed `release/rollback.json` with `version`, `digest`, `source`, `run` and `attempt`
overrides the resolution and is verified the same way.

`"ref": "refs/heads/main"` pins a signed `main` build instead of a tag. It exists for one release:
no TabUp release before 0.7.8 has an arm64 image, and the host runs the signed `main` build
`sha-29f7268`. So 0.7.8 returns to exactly that. **Remove `release/rollback.json` once 0.7.8 is
published**; from then on the previous release resolves by itself.

## Deployment lane

`release/deploy.json` tells the KaiCorp CD host how to treat a release:

- `{"deploy": "auto"}`: patch and minor releases are promoted automatically after their CI.
- `{"deploy": "manual", "reason": "..."}`: the host waits for an operator cutover.

CI refuses `auto` when anything under `internal/db/` (the Go server's schema and boot
migrations; `src/db/` for the Node releases) changed since the previous release. That
directory holds the schema and the migrations that run at every boot, including `DROP COLUMN`
and one-off repairs. An older release may not survive them, and synthetic data cannot prove it
will. Major versions are always manual on the host.
