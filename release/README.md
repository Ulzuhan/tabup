# Rollback pair and deployment lane

## Previous release

CI tests every candidate against the **previous published release**: the highest `v0.x.y` tag
that is not newer than `package.json`, is not the commit under test, and has a successful
`docker.yml` publication for its exact commit. For a tag build that is the tag just below; for a
pull request or `main` it is the latest release. The KaiCorp CD host promotes releases one at a
time and in order, and only ones that published, so this is the release it will be running when
it reaches the candidate.

A tag that never published is skipped, never trusted: `v0.7.8` was tagged, its build was refused
by the check on the Zod copy inside Next's runtime, and the host went from 0.7.7 straight to
0.8.0. Tags are tried from the highest down until one has a successful run; if none has, nothing
is built.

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
overrides the resolution and is verified the same way. **There is none today**: the previous
release resolves by itself.

`"ref": "refs/heads/main"` pins a signed `main` build instead of a tag. 0.7.8 and 0.8.0 used it:
no TabUp release before them had an arm64 image, and the host ran the signed `main` build
`sha-29f7268`, so both returned to exactly that. The pin was removed in 0.8.1, whose previous
release is 0.8.0, the first Go release.

## Deployment lane

`release/deploy.json` tells the KaiCorp CD host how to treat a release:

- `{"deploy": "auto"}`: patch and minor releases are promoted automatically after their CI.
- `{"deploy": "manual", "reason": "..."}`: the host waits for an operator cutover.

CI refuses `auto` when anything under `internal/db/` (the Go server's schema and boot
migrations) changed since the previous release. That directory holds the schema and the
migrations that run at every boot, including `DROP COLUMN` and one-off repairs. Even a comment
there makes the release manual: the rule compares paths, not meaning. An older release may not survive them, and synthetic data cannot prove it
will. Major versions are always manual on the host.
