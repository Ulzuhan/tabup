# TabUp on Go

TabUp's server moves from Next.js (Node) to a single Go binary. The React UI
stays (built with Vite later). The plan is `historia/46` in kaicorplabs-infra.

The rule for the whole port: **over HTTP, the Go server behaves exactly like
the Node one** (routes, status codes, JSON bodies, cookies, headers), and it
reads and writes **the same SQLite file** in Node's format. The 13 black-box
suites in `scripts/test-*.mjs` are the spec; their assertions do not change.

## Since 0.8.1: the Node server is gone from the tree

0.8.0 shipped the Go server; 0.8.1 deleted what it replaced: `src/db/`, the
server half of `src/lib/` (auth, oidc, backchannel, store, push, rates,
receipts, housekeeping, errors, api-error, body, authorize, request-origin,
amount), `src/i18n/server.ts`, the Next-only scripts, and
`scripts/backup-db.mjs` and `scripts/reset-password.mjs`, which are now
`tabup backup-db` and `tabup reset-password` (`internal/operator`).
`src/lib/` keeps only what the browser imports (balances, recurring, types,
the write queue and friends).

The Go comments that say "X is `src/lib/y.ts`" name the file X was ported
from. Read it at the tag: `git show v0.8.0:src/lib/auth.ts`. The ones under
`internal/db/` were left as they are on purpose: any change there, even to a
comment, makes the release manual (`scripts/rollback-baseline.py`).

## Layout

```
cmd/tabup/              main: config, open + migrate, serve, graceful shutdown, `tabup health`,
                        `tabup backup-db`, `tabup reset-password`
internal/config/        every environment variable, read once, Node's defaults and quirks
internal/db/            Open (pragmas), Migrate (exact port of src/db/index.ts), NowMS, NewID, InTx
internal/db/schema.sql  the CREATE block of migrate(), verbatim — do not reformat
internal/apierr/        ERROR_TEXT of src/lib/api-error.ts; since 0.8.1 the only copy
internal/auth/          src/lib/auth.ts: users, scrypt, sessions, throttle, registration,
                        approvals, reset links, OIDC account linking
internal/errlog/        src/lib/errors.ts: the error_log table
internal/jsstr/         JavaScript string/number semantics (length, trim, slice, lower, Number)
internal/model/         EMOJIS, CURRENCIES, CATEGORIES, TRIP_KINDS (generated from types.ts)
internal/store/         src/lib/store.ts; access.go is the core's part
internal/httpapi/       router, middleware, core routes, stubs for the rest
internal/operator/      backup-db and reset-password (0.8.1), the old operator scripts
```

## Who owns which file

Four people (or agents) extend the core in parallel. To stay out of each
other's way, **edit only the files you own**; ask for a core change instead of
making it.

| Owner | Files |
|---|---|
| core | `cmd/tabup/main.go` (except your line in `deps`, see below), `internal/{config,db,apierr,auth,errlog,jsstr,model}/**`, `internal/store/access.go`, `internal/httpapi/{server,middleware,respond,origin,authorize,deps,health,auth_routes}.go`, `scripts/*.sh` launch lines |
| trips | `internal/httpapi/stub_trips.go` (+ new files), `internal/store/**` except `access.go` |
| integrations | `internal/httpapi/stub_integrations.go` (+ new files), new packages for rates, push, receipts, recurring, housekeeping |
| identity | `internal/httpapi/stub_identity.go` (+ new files), a new package for OIDC discovery, PKCE, code exchange, back-channel logout |
| web | `internal/httpapi/stub_pages.go` (+ new files), `internal/web/**`, `src/app/**`, `src/components/**`, `Dockerfile`, `.github/**`, `package.json` |

Every route Node served is already registered in `server.go` and points at a
method on `*Server`. Each method lives in exactly one stub file and answers
`501 {"error":"not implemented","code":"not_implemented"}` until its owner
replaces it. Keep the method names. Each stub file also declares its domain's
state struct (`tripsState`, `integrationsState`, `identityState`,
`pagesState`, fields of `Server`) and an `initX()` that `New` runs before
serving. Add your fields and setup there, not in `server.go`.

| File | Handler methods |
|---|---|
| `stub_trips.go` | `listTrips`, `createTrip`, `getTrip`, `updateTrip`, `deleteTrip`, `addExpense`, `updateExpense`, `deleteExpense`, `addPayment`, `deletePayment`, `listComments`, `addComment`, `deleteComment`, `claimCandidates`, `claimMember`, `tripActivity`, `tripPayTo`, `createInvite`, `exportTrip`, `joinTrip`, `exportAccount`, `deleteMe` |
| `stub_integrations.go` | `rates`, `pushStatus`, `pushSubscribe`, `pushUnsubscribe`, `uploadReceipt`, `getReceipt`, `listRecurring`, `addRecurring`, `updateRecurring`, `deleteRecurring`, `exportRecurring`, `StartBackground` (housekeeping) |
| `stub_identity.go` | `oidcStart`, `oidcCallback`, `backchannelLogout`, `readReset`, `redeemReset`, `adminUsers`, `adminUpdateUser`, `adminErrors`, `adminUpdateErrors` |
| `stub_pages.go` | `pageHome`, `pageLogin`, `pageSettings`, `pageAdmin`, `pageRecurring`, `pageTrip`, `pageTripPrint`, `pageJoin`, `pageReset`, `robotsTxt`, `sitemapXML`, `manifest`, `staticOrNotFound` |

## Cross-domain interfaces (`internal/httpapi/deps.go`)

A domain calls another one only through these interfaces. `main.go` wires
no-op defaults, and the owner replaces **its own line** in the `deps` block.
The lines are separated by comments so that parallel edits merge cleanly.

| Interface | Owner | Port of | Used by |
|---|---|---|---|
| `Invites.Read(ctx, token) (*InviteDetails, error)` | trips | `readInvite` | register, `/join/{token}` page |
| `Invites.Redeem(ctx, token, *auth.User) (*RedeemedInvite, error)` | trips | `redeemInvite` | login, register, `/api/join` |
| `Rates.Convert(ctx, amount, from, to, onMS) (Conversion, error)` | integrations | `convertTo` (`ErrNoRate` = it threw) | expense, payment, recurring |
| `Notifier.Notify(userIDs, Notification)` | integrations | `notify` (fire and forget) | expense, payment, comment, trip PATCH |
| `Receipts.Delete(ctx, tripID, filename) error` | integrations | `deleteReceipt` | expense DELETE |
| `SessionEnder.EndSessionURL(ctx) (string, error)` | identity | `endSessionUrl` | logout |

Plain helpers the core already provides: `store.AccessLevel`,
`store.OthersInTrip` (recipients for `Notify`), `store.OwnedTripCount`,
`store.IsValidID`, `config.Config.OCRMode()`, `httpapi.RoundCents` /
`JSRound` (`Math.round`), every account function in `internal/auth`, and the
error log in `internal/errlog`.

## Conventions

**Refusals.** `fail(w, apierr.X, status, Field{...}...)` writes
`{"error": <English>, "code": <code>, ...extra}` with keys in that order, as
`fail()` did. A route that caught and recorded an error in Node does the same
here: `s.logError(r, "POST /api/trips/[id]/expense", err)` then
`fail(w, apierr.SaveFailed, 500)`. Use **the same context strings** as the TS
so a database moved between servers keeps counting one failure on one row.
An error Node never caught is `s.internalError(w, r, err)`: an empty 500 and a
stderr line, as Next did. Never answer a malformed body with a 5xx (the API
suite counts them).

**Request bodies.** `body, ok := jsonBody(r)`; `!ok` → `fail(w, apierr.BadJSON,
400)`. It enforces `application/json`, which is the CSRF defence for every
route with a body. `Body` answers the TypeScript's `typeof` questions:
`String`, `Number`, `Bool`, `Has` (`!== undefined`), `IsNull`, `Raw`. Routes
that write without a body (DELETE trip, invite, receipt upload, logout) must
call `s.isSameOriginMutation(r)` first, as in Node.

**Authorization.** `s.currentUser(w, r)` for a session; `s.authorizeTrip(w, r,
id, NeedRead|NeedWrite|NeedOwn)` for anything under `/api/trips/{id}`. Both
write the refusal themselves and return `ok=false`.

**JSON out.** `writeJSON(w, status, v)`: `application/json` without charset, no
trailing newline, `<>&` not escaped. A field Node left `undefined` is omitted
(`omitempty` or a pointer with `omitempty`); a field that was `null` is a
pointer without `omitempty`. Add `+ 0` to any figure that can be `-0`
(`JSON.stringify(-0)` is `0`; Go prints `-0`). Use `orderedObject` when key
order is part of what a test compares.

**JavaScript semantics.** Lengths, trims and slices that the TS did on strings
are UTF-16 operations: use `jsstr.Len`, `jsstr.Trim`, `jsstr.Slice`,
`jsstr.Lower` and `jsstr.Number`, not `len`, `strings.TrimSpace` or
`strconv`. An emoji is two units; `"".length` limits were measured in units.

**SQL.** Hand-written, `?` placeholders, the statements Drizzle generated,
same semantics. There is **one connection**: inside `db.InTx` (or any
`*sql.Tx`), use the `tx` for every statement. A query on `s.db` from inside a
transaction waits forever. Functions that work both ways take a `db.Querier`.
No new DDL: `internal/db/schema.sql` and `migrate.go` are the schema.

**Values.** Timestamps are milliseconds (`db.NowMS()`), ids are 32 hex
(`db.NewID()`), booleans are 0/1 (`db.Bool`), amounts are REAL (`float64`).
`isoDay` (the day of an expense) depends on the process time zone, as in Node:
set `TZ` explicitly in the image.

**Logging.** `s.logger` (stderr), lines prefixed `[tabup]`. Failures worth an
admin's attention also go to `s.logError`.

## Running the suites against Go

The launchers take `TABUP_SERVER_CMD`, a command that reads `HOSTNAME`,
`PORT` and the `TABUP_*` variables. Without it they start `./build/tabup`.
Use a path relative to the repository root, or an absolute one.

```sh
CGO_ENABLED=0 go build -o build/tabup ./cmd/tabup        # build/ is git-ignored
TABUP_SERVER_CMD=./build/tabup ./scripts/run-suites.sh           # all, or: auth api money ...
TABUP_SERVER_CMD=./build/tabup npm run test:identity             # scripts/test-identity.sh
TABUP_SERVER_CMD=./build/tabup npm run test:backchannel          # scripts/test-backchannel.sh
TABUP_SERVER_CMD=./build/tabup npm run test:restart              # scripts/test-restart.sh
```

`test:recurring` imports `src/lib/recurring.ts` and needs no server. The
email-linking checks of the old `test:enlace` are Go tests since 0.8.1
(`internal/auth/identity_test.go`). The launchers wait for `GET /login` to answer below 400, so the stub
pages already let them run.

Go's own tests: `go test ./...`. The schema test compares a migrated empty
database with `internal/db/testdata/schema.golden`, a dump of what Node
creates; how to regenerate it is at the top of `internal/db/schema_test.go`.

## Declared differences from Node

| What | Node | Go | Why |
|---|---|---|---|
| `Cache-Control` on `/api/*` | none (route default) | `no-store` | plan §2.6; a handler can override it (receipt photos) |
| JSON request bodies | unbounded | 1 MiB, larger is `400 bad_json` | nothing legitimate comes close |
| Methods no route has (TRACE, PROPFIND…) | 500 or 400 | 405 | Next's answers were accidents |
| Security headers on the trailing-slash 308 | absent | present | one middleware for all |
| Secure cookie | standalone forces `NODE_ENV=production` | only with `NODE_ENV=production` | the image sets it, as today |
| CSP in development | `'unsafe-eval'` with `next dev` | never | nothing evaluates code |
| Concurrent scrypt | libuv's 4 threads | semaphore of 4 (32 MiB each) | same bound, made explicit |
| Receipt formats | anything sharp decodes | JPEG, PNG, GIF, WebP, TIFF; AVIF and SVG refused | pure Go, no libvips (plan D4) |
| Receipt decode budget | up to 268 MP | 256 MiB shared; larger is `not_an_image` | memory on an 8 GiB host |
| Re-encoded receipt size | mozjpeg | ~35 % larger, still below the originals | stdlib-based encoder |
| Recurring dates | V8's free-text `Date.parse` | ISO, ms, numeric Y-M-D and M/D/Y | no V8 parser in Go |
| `/api/join` with a non-string token | 500 | 404 | Node threw |
| An array used as an id in a body | threw (500) | not found | |
| Push endpoints | Node's checks | also refuses hosts ending in a number or non-ASCII, private IPs; 30 s timeout | |
| OIDC provider responses | unbounded | 1 MiB | |
| Non-string `name` from userinfo | failed the sign-in for a new account | treated as absent | |
| JWKS keys | any | RSA only | the provider signs RS256 |
| No-JS join form | `GET` | `method="post"`, so a password never lands in the URL | |
| `/trip/{id}/print` | server-rendered | drawn in the browser from `GET /api/trips/{id}`; access checked in Go | |
| Time zone | host's | the image sets `TZ=UTC` (built with `timetzdata`) | `isoDay` was implicit |
| `U+2028`/`U+2029` in JSON strings | raw | ` `/` ` | encoding/json; same value once parsed |
