# TabUp for agents

Since 0.8.0 the server is a single Go binary (`cmd/tabup`, `internal/**`) and the UI is React
built with Vite (`src/`, output embedded from `internal/web/dist`). There is no Next.js any more.

- Read `docs/GO-PORT.md` first: layout, conventions, the declared differences from the Node
  server, and how to run the HTTP suites (`go build -o build/tabup ./cmd/tabup`, then
  `./scripts/run-suites.sh`).
- The SQLite file must stay readable by the previous release: no schema change in a release
  that also changes something else, and any change under `internal/db/` is a manual release
  (`release/deploy.json`, `scripts/rollback-baseline.py`).
- `deploy/rehearsal/rehearsal.sh` tests every published image against the previous release
  (previous → candidate → previous) before it is published.
