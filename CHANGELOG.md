# Changelog

## 2026-12-30 — 0.16.1 · Receipt uploads

- Reduce peak memory when several people add large photos. TabUp now queues work by image size, so a burst of large uploads may take longer.
- Keep the original photo in the open editor for retries and check group access again before saving the processed receipt.
- Keep the database, past receipts, balances and payments compatible with 0.16.0.

## 2026-12-30 — 0.16.0 · Account sessions

- Check the individual Account session before accessing a private group or submitting an expense when the local channel is enabled. Sign in once to replace an older session.
- A temporary check failure can be retried. Existing group permissions, balances and shared expense history are preserved.

## 2026-12-28 — 0.15.2: dependency updates from Renovate

Dependency updates that Renovate merged after CI passed. No change to
TabUp's own code, database schema, API, sessions or runtime
configuration. `release/deploy.json` is `auto`.

- Update Node.js to 5f34ae8 (#83)
- Update menores y parches (#85)
- Update module golang.org/x/crypto to v0.62.0 (#86)
- Lock file maintenance (#87)

## 2026-12-27 — 0.15.1 · Application menu

- Use the common application menu and keyboard navigation without interrupting group selection, payments or offline work.

## 2026-12-26 — 0.15.0 · Shared expenses from TripPanel

- Review the payer, participants, exchange rate and balance before adding a travel expense to a group. If the group changes, review the split again.
- A single confirmation saves the expense and receipt together. Opening the receipt again or retrying after a lost connection keeps one expense.
- See which expenses came from TripPanel and edit them in the group. Booking details, tickets and private notes stay in TripPanel.
- The integration is optional. Both services must be configured and signed in with the same account. The SQLite schema is unchanged.

## 2026-12-24 — 0.14.1 · Offline handover

- Restore the offline group copy when a browser opens a page through the
  previous service worker during an update. Pending entries, sign-in and
  the SQLite schema keep their current formats.

## 2026-12-24 — 0.14.0 · Group sync and offline recovery

- Keep group balances and the group list up to date across devices. Open
  the cloud button to check the last confirmed update and pending entries.
- Open a group online once to use it offline. New expenses and payments
  can wait in that browser for the author to reconnect. Reopening a tab or
  losing a confirmation no longer requires re-entering a saved draft.
- Compare two edits to an expense and review the combined result. Review
  a pending payment when the balance changes. Keep an unsent note if group
  access is withdrawn. Edits, corrections, photos and closure require a connection.
- Isolate the offline view by account. Keep payment instructions, invitations,
  photos and exports out of the offline cache. Revalidate the service worker
  on updates.
- The new controls are available in English, Spanish, French and German.
  SQLite and the draft store keep their existing schemas. Suspend writes
  before reverting to 0.13.0 because it cannot enforce the new retry rules.
  See [group sync and recovery](docs/SYNC.md).

## 2026-12-24 — 0.13.0 · Payments and group closure

- Review who owes whom and how each expense contributes to the balance.
  Preview a full or partial payment and the resulting balances before saving.
- Record the currency, date, method and an optional note. Corrections preserve
  the original amount and reuse the recorded rate where available. The
  author or group owner can correct or void a payment with a reason.
- Review the history, download the CSV or print the group statement. Private
  payout instructions stay out of the report and offline cache.
- Close a group when every balance is zero. Closing retires outstanding
  invitations. The owner can reopen the group without reviving old links.
- Recover pending payments after losing a connection. Conflicting balances
  require review before retrying.
- Use the new screens in English, Spanish, French or German. The SQLite
  schema is unchanged. Version 0.12.0 reads the active amounts but cannot
  enforce group closure or maintain the new history. Block writes on
  downgrade and see the [ledger notes](docs/LEDGER.md#payments-and-group-closure).

## 2026-12-24 — 0.12.0 · Expenses, receipts and invitations

- Open a group to search its history, inspect an expense or use it as the
  starting point for another. A duplicate starts without the original photo.
- Split a bill equally, by parts, by percentage or by exact amount. See each
  share before saving. Editing a note or a receipt keeps the original
  exchange rate and recorded shares.
- Attach a receipt, zoom in or rotate it. Automatic reading remains optional.
  The offline cache excludes photos and invitation pages.
- Invite someone to take an existing place in the group or add a new
  participant. A personal link works once, expires after seven days and can
  be revoked. Joining keeps the participant's previous balance and history.
- Review conflicting edits before saving again. Retrying after a lost
  response keeps the original transaction identifier.
- Use these views in English, Spanish, French and German on desktop and
  mobile. Existing ledgers use the same SQLite schema. See the
  [ledger notes](docs/LEDGER.md) before rolling back with live personal links.

## 2026-12-24 — 0.11.0 · Groups and balances by currency

- Find your own and shared groups with search and filters. Pin a group,
  choose a cover or archive it for yourself without changing anyone else's view.
- See what you owe and what others owe you in each currency. Filtering or
  archiving groups keeps your totals intact. Hide amounts on a shared screen.
- Review recent activity, add an expense or record a payment from the
  group panel. Open the full ledger for the complete history.
- Pause and resume private fixed costs. Keep pending changes with their
  account when a device reconnects.
- Use the new views in English, Spanish, French and German on phones and
  desktops. Existing groups, receipts, expenses and payments keep their
  current format.

## 2026-12-23 — 0.10.0 · Balances and partial payments

- Preview every share down to the last cent. Show how much each person
  will owe or receive after a partial payment. Flag any excess before saving.
- Keep earlier settlements intact when rounding tied shares. Separate
  repayments from the cost of expenses in the group view, printout and
  detailed CSV. Keep the original CSV available to existing clients.
- Show the exchange rate and converted amount. Preserve the original
  conversion when editing a note and ask for review if the quote changes.
- Reuse the same identifier on retries so an interrupted response cannot
  duplicate an expense, a payment or its activity entry. Keep pending
  entries with the account that created them.
- Update the English, Spanish, French and German interfaces.

## 2026-12-23 — 0.9.6 · Shared navigation

- Update the shared navigation to 0.2.2. Keep the existing app switcher links when there are no theme-specific alternatives.

## 2026-12-22 — 0.9.5 · Recurring charges and receipt backups

- Start forecasts at the first scheduled charge on or after the start of
  a recurring expense. Exclude charges at the instant of cancellation.
- Check every receipt photo referenced by a snapshot before publishing the
  database backup. Keep matching photo archives when rotating older backups.

## 2026-12-21 — 0.9.4 · Games

- Add Games to the app switcher in all four languages.

## 2026-12-21 — 0.9.3 · OneLeft

- Add OneLeft to the app switcher in all four languages.

## 2026-12-16 — 0.9.2 · Status navigation

- Open the StatusDrop dashboard from the app switcher. Keep System status on
  the public board for visitors and signed-in users in all four languages.
- Pin the release builder to the patched Go 1.27.5 multi-platform image.

## 2026-12-15 — 0.9.1 · Language and theme preferences

- Remember the selected language and theme when opening KaiCorp Account and
  switching between hosted tools. Keep sign-in URLs and session handling
  unchanged.

## 2026-12-14 — 0.9.0 · Shared expenses in four languages

- Explore a weekend in Lisbon on the landing page. Switch between expenses
  and suggested payments, simulate settling the group and reset the example.
- See what you owe and what others owe you, grouped by currency. Filter
  groups by their settlement status and review recurring costs.
- Select a suggested payment to open an editable draft. Recording it updates
  the balance while keeping everyone's original share visible in the group
  and the printable report.
- Use TabUp in English, Spanish, French or German. Switching languages keeps
  the current group and unsaved form entries open.
- Group links, the database schema, API and runtime configuration are unchanged.

## 2026-12-14 — 0.8.7 · Shared navigation

- Use the shared KaiCorp app switcher in four languages. Keep language and
  theme independent while preserving the current group and tab.

## 2026-12-08 — 0.8.6: dependency updates from Renovate

Dependency updates that Renovate merged after CI passed. No change to
TabUp's own code, database schema, API, sessions or runtime
configuration. `release/deploy.json` is `auto`.

- Update actions/setup-node action to v7.2.0 (#43)
- Update menores y parches (#44)

## 2026-12-06 — 0.8.5: TripPanel in the app switcher and footer

- The KaiCorp app switcher and the footer list TripPanel
  (`trippanel.kaicorplabs.com`), after LinkUp, as the KaiCorp Labs home page
  does. Signed in, the switcher link carries `/?sso=1` like the other tools.
- Both copies of the list change together: the Go one in
  `internal/httpapi/pages_render.go`, which draws the switcher and the footer
  before React loads, and the React components in `src/components/`, which
  draw them afterwards.
- No change to the data: nothing under `internal/db/` changed, nor the API,
  sessions or runtime configuration.
- Released by hand because the change reaches the image, which the automatic
  release counts as human; from here it goes back to Renovate's updates.
  `release/deploy.json` stays `auto`.

## 2026-12-04 — 0.8.4: CI no longer asks the public rate API

- No change for anybody using TabUp, and none to the data: nothing under
  `internal/db/` changed, and a server without the new variable behaves
  exactly as 0.8.3.
- New `TABUP_RATES_URL`: where the Frankfurter API lives, the public one when
  unset. https, or http only on loopback, like the other URLs the server calls.
- CI serves fixed tables from `scripts/fake-frankfurter.mjs` and points every
  server of the "Server and suites" job at it. The money suite failed now and
  then on "converts to two different figures": when the past day's table did
  not arrive in time, the server fell back to today's rate, as it should, and
  both figures came out the same. That depended on the network, not on TabUp.
- Released by hand because the change touches the server and CI, which the
  automatic release counts as human; from here it goes back to Renovate's
  updates. `release/deploy.json` stays `auto`.

## 2026-12-04 — 0.8.3: dependency updates from Renovate

Dependency updates that Renovate merged after CI passed. No change to
TabUp's own code, database schema, API, sessions or runtime
configuration. `release/deploy.json` is `auto`.

- Update module modernc.org/sqlite to v1.64.0 (#37)

## 2026-12-04 — 0.8.2: build-only dependencies and patched transitive packages

- No change for anybody using TabUp, and none to the data: nothing under
  `internal/db/` changed and the Go server is the same code as 0.8.1.
- `shadcn` moves to `devDependencies`. TabUp only uses it while building the
  interface (`@import "shadcn/tailwind.css"`); the image is Go and carries no
  `node_modules`.
- The lockfile picks up the patched versions of the five transitive packages
  that Dependabot flagged, all of them pulled in by the `shadcn` CLI:
  cross-spawn 7.1.2, systeminformation 5.33.31, zod 4.6.7, fast-uri 3.1.9 and
  ip-address 10.7.7. All were published before 2026-12-01, so Renovate's
  3-day rest still holds.
- Also released here: what merged since 0.8.1, that is Node 26 for the build,
  the minor and patch updates of #12 and the Renovate settings of #31 to #34.
  `release/deploy.json` stays `auto`.

## 2026-12-02 — 0.8.1: the Node server leaves the repository

- No change for anybody using TabUp, and none to the data: the image serves
  the same interface (the Vite build is byte for byte the same) and nothing
  under `internal/db/` changed, so this is an automatic release again.
- Removed the Node server that 0.8.0 replaced and that nothing built any more:
  `src/db/`, the server half of `src/lib/`, `src/i18n/server.ts`, and the
  scripts that only made sense for it (`prepare-standalone.mjs`, and the check
  of the Zod copy inside Next's runtime with its test). The Go comments that
  name a TypeScript file name the one they were ported from, at `v0.8.0`.
- Removed `scripts/migrate-json.mjs`, the importer from the one-JSON-file-per-
  trip storage of the first version: every instance moved to SQLite long ago.
- The operator scripts are subcommands of the binary, so they also work inside
  the image, where there is no node: `tabup backup-db [dir]` (SQLite's backup
  API, integrity check before rotating, private files, the receipt photos
  alongside, optional rsync) and `tabup reset-password --list | <email>
  [password]` (the server's own password hash, sessions signed out in the
  same transaction, the same refusals). They replace `scripts/backup-db.mjs`
  and `scripts/reset-password.mjs`, and `better-sqlite3` leaves the
  dependencies. Two deliberate differences: the photo archive comes from
  `TABUP_DATA_DIR/receipts`, where the server keeps photos, instead of the
  folder next to the database (the same folder in the image and the systemd
  unit), and a password is now hashed at the server's current cost (scrypt
  N=32768, p=3) instead of the older one the script still used.
- The email-linking checks (`npm run test:enlace`, which imported the deleted
  TypeScript) are Go tests of the same four cases in `internal/auth`.
- The previous release is the highest tag whose own publication succeeded: a
  tag that never published, like `v0.7.8`, is skipped instead of failing the
  build. `release/rollback.json`, which pinned the `main` build `sha-29f7268`
  for 0.7.8 and 0.8.0, is gone; 0.8.1 returns to 0.8.0. Only `internal/db/`
  decides the deployment lane now that `src/db/` does not exist.
- `deploy/tabup.service` runs the Go binary (`/usr/local/bin/tabup`) instead
  of `node server.js`, and README and DEPLOYMENT describe the Go server and the
  Vite interface.

## 2026-12-02 — 0.8.0: the server is Go, the UI is React built with Vite

- The Node/Next.js server is replaced by a single Go binary that serves the
  same API, the same pages and the same SQLite file. The React UI is unchanged
  and is now built with Vite and embedded in the binary. Next.js is gone, and
  with it the Zod copy in its runtime that blocked 0.7.8 (GHSA-mrhx-c7xc-m3w5).
- Same data, both ways: the boot migrations are the same SQL in the same order,
  and the release is tested previous (the Node build that runs today) → Go →
  previous over one SQLite file, on amd64 and arm64, before it is published.
- All 13 HTTP suites pass against the Go server without changing an assertion.
  The few intended differences are listed in `docs/GO-PORT.md`; the visible
  ones: receipts in AVIF or SVG are refused, the no-JS join form posts instead
  of putting the password in the URL, and the print view is drawn in the
  browser.
- A manual release (`release/deploy.json`): the KaiCorp host cuts it over under
  supervision.

## 2026-12-02 — 0.7.8: the first release with an arm64 image

- Names what has been running since 0.7.7 from the `main` build `sha-29f7268`:
  single sign-on with KaiCorp accounts, JSON/HTML error pages, the shared
  KaiCorp chrome and editorial brand, English by default, and native
  amd64 + arm64 images. 0.7.7 was only published for amd64.
- Adds what came after it: minor dependency updates with a matching lockfile,
  vulnerable versions blocked and the index verified before publishing, the
  Debian layer refreshed on every publication, `/healthz`, and the return test
  against the previous release described below.
- No change to the database schema or its boot migrations since 0.7.7.

## 2026-12-02 — Every release is tested against the one it replaces

- `/healthz` answers 200 only when the database does. The container
  `HEALTHCHECK` uses it instead of `/login`, which answered 307 without opening
  the database.
- Before a release is published, its exact image is run against the previous
  release on amd64 and arm64: previous → candidate → previous over one
  synthetic SQLite database. The release is not published if that fails.
- The image names the release it was tested against in
  `io.kaicorp.tabup.rollback-image`, and `release/deploy.json` says whether the
  KaiCorp host may deploy it by itself. Any change under `src/db/` makes it a
  manual release.
- The first such release returns to the signed `main` build the host runs today
  (`sha-29f7268`), pinned in `release/rollback.json`, because no earlier release
  has an arm64 image.

## 2026-09-14 — Rebuild for two Debian security fixes

- No application change. The weekly scan of what is running found two fixable
  HIGH advisories in the 0.7.6 image — `libpcre2-8-0` 10.42-1, patched by Debian
  in 10.42-1+deb12u1 (CVE-2026-86145 and CVE-2026-89161) — and a rebuild is the
  whole fix: the runtime stage already runs `apt-get upgrade`.
- Release builds no longer reuse the layer cache. That is what made the rebuild
  necessary rather than automatic: the `apt-get upgrade` layer was being served
  from cache, so the upgrade never ran in the image that shipped. Builds from
  `main` still use the cache; a tag now builds from scratch.

## 2026-09-11 — Minor and patch dependencies, by hand

- Sixteen packages move to the versions Renovate had been proposing since 30-08:
  `@base-ui/react` 1.6.0 → 1.8.0, `lucide-react` 1.28.0 → 1.45.0, `shadcn`
  4.16.1 → 4.21.0, `tailwindcss` and `@tailwindcss/postcss` 4.3.0 → 4.3.3,
  `react` and `react-dom` 19.2.4 → 19.3.0, `better-sqlite3` 13.0.2 → 13.0.3,
  `eslint` 9.39.4 → 9.39.5, `sonner` 2.0.7 → 2.0.8, `tsx` 4.23.5 → 4.23.13,
  `postcss` 8.5.25 → 8.5.28, `nanoid` 3.3.18 → 3.3.19 and the `@types/*`.
- Done by hand because that pull request could not be merged: it changed
  `package.json` and left the lockfile behind, so `npm ci` failed on it every
  time — before and after a rebase.
- No application code changed. The whole battery passes: route types, types,
  lint, build, the eleven suites (488 assertions), back-channel logout,
  delegated identity, verified e-mail linking and recurring dates outside UTC.
  The interface was also looked at, since this moves the component library, the
  icons and Tailwind: both public pages render with their styles, their icons
  and no console errors.

## 2026-09-11 — Next 16.3.5: two unauthenticated RCEs

- **next 16.2.12 → 16.3.5.** Closes two critical advisories: unauthenticated
  remote code execution in the Image Optimization API when AVIF files are
  handled, and an equivalent one on Windows-hosted servers — that second one
  does not reach this image, but it travels in the same version. Both fixed
  upstream in 16.3.3.
- Alongside it: **sharp 0.35.3 → 0.35.4** (libheif), fast-uri 3.1.5 → 3.1.7,
  js-yaml 4.3.1 → 4.3.2, hono 4.12.34 → 4.13.7 and qs 6.15.3 → 6.16.0.
  `npm audit` goes from thirteen open advisories to none.
- `eslint-config-next` follows the Next version. No application code changed:
  route types, types, lint and build are clean, and the whole battery passes —
  eleven suites, back-channel logout, delegated identity, verified e-mail
  linking and recurring dates outside UTC.

This is a dependency release. Nothing in the data, the configuration or the
access model changes.

## 2026-09-04 — CI coverage

- Run `npm run test:enlace` in CI so the nine inter-service link checks cannot
  be skipped by an otherwise successful build. No application code or version
  change; the deployed application image remains 0.7.4.
