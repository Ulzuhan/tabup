# Group ledger

The trip page and the overview drawer use the same React editor and write queue. The entry URL can contain a tab, an expense ID or a participant ID. Unsubmitted form data stays in memory. See [group sync and recovery](SYNC.md) for submitted drafts. Browser Back and Escape protect dirty input. A committed expense can be selected directly through the URL.

## Monetary invariants

- Store the original amount, currency, timestamp and conversion as before. A note, category, attachment or split change must preserve the existing exchange-rate snapshot. A change to amount, day or currency obtains a new quote.
- Compute totals in integer cents. The existing ledger allocation order resolves ties. Only active selections receive weights. A payer can be excluded. The UI can display equal shares, relative parts, percentages or exact amounts in the original currency.
- Existing proportions are authoritative. The optional `splitMode` uses `equal` without weights, `shares` with positive hundredths of parts, `percent` totalling 10,000, or `exact` totalling the original amount in cents. Existing arbitrary weights stay unchanged on unrelated edits. If original data has no hint, percentages or exact amounts may be inferred for display. Ambiguous amounts use the percentage convention when weights sum to 10,000. The UI does not rewrite the weights just to label them.
- The optional key `tabup.split.v1.<trip>.<expense>` in `app_settings` retains the entry mode. The statement still comes from `expense_splits`. A missing or inconsistent hint falls back to the recorded weights. The schema is unchanged and v0.11.0 reads the same financial data.
- A new expense or payment keeps one client ID across lost responses and retries. Unknown rates never enter totals as zero-cost transactions. Updates and expense deletion may include `expectedVersion`. A conflicting edit is rejected with 409. Existing clients can omit that field. Stale edits are not replayed from the offline queue.

## Receipts

A new attachment stays in browser memory until saving or explicitly requesting a reading. Images use the existing sanitiser. Normal uploads use `scan=false`. The optional reading button follows the server's OCR configuration and shows a warning for a remote endpoint. The ledger requests private, non-stored copies. The service worker does not persist receipts or invitation pages. Duplicating an expense creates a new draft without the previous photo. Removing a photo only deletes its file after a successful write and a check for any other references in the same group.

## Invitations

The existing group invitation endpoint still accepts an empty body or an empty object for a reusable general link. Owner-only, same-origin POST requests to `/api/trips/{id}/invite` support three additional actions.

| Action | Input | Effect |
|---|---|---|
| `list` | No other field | Active reservations and unlinked member IDs. Never returned as part of the trip ledger. |
| `issue` | Either `memberId` or a new `name` | Reserve an existing position or create a new participant with no shares in previous expenses. Reopening an active reservation returns the existing token. |
| `revoke` | `token` | Invalidate only the named personal link and preserve all ledger entries. |

A personal invitation is a bearer link for one participant, valid for seven days. It does not assert a person's legal identity. Use a trusted channel. Prior invitations tied to an email require the intended address. A signed-in guest can see their reserved balance before joining. The anonymous page omits financial details. A different seat cannot be claimed by an already-seated user. The grant, seat binding and token consumption commit together. A missing, removed, expired or consumed reservation cannot become a general invite. The previous release predates this check. Revoke outstanding new personal links before any future application rollback to that release.

## Payments and group closure

The Payments tab and the overview use the same editor. A settlement records
a transfer that the participants have already made. TabUp does not move
money. Balances, suggestions and the report use the current ledger at the
group's precision. The browser report includes revisions and closures. The
existing HTTP CSV endpoint retains its original layout for integrations.
Payout details are excluded from history and the printable report. Notes
are visible to group participants and may be exported.

### API

- `GET /api/trips/{id}` includes `settlementHistory`, the current `payments`
  and a `closedAt` timestamp when closed. The active invitation count is
  available to the owner for the closing confirmation. The account export
  also carries the history. Entries include the actor's display name and
  snapshots of the parties, without retry keys.
- `POST /api/trips/{id}/payment` uses `from` and `to` member IDs, a positive
  `amount`, `currency`, `date` in epoch milliseconds, `offset` in minutes east
  of UTC, optional `note` (up to 240 UTF-16 code units), `method` (`bank`,
  `cash` or `otherMethod`), `expectedBase`, `expectedVersion` and a fresh
  `clientId`. The UI encodes the selected calendar date in UTC. New
  settlements check both balances and the displayed conversion. The older
  payment format remains readable and supported.
- `PATCH /api/trips/{id}` with `settlement` set to `correct` or `void`
  requires the current `expectedVersion`, `paymentId` and a `reason`.
  Use `amountMistake`, `personMistake`, `detailsMistake`, `duplicatePayment`,
  `notPaid` or `otherReason` with a nonempty `detail` (up to 160 UTF-16 code
  units). A correction supplies the replacement fields without a new retry
  key. Only the author or owner can revise a payment. The limit is checked
  after excluding its old contribution. An unchanged amount and currency
  preserve the original base amount. Changing only the amount reuses the
  saved quote when available. A missing historical quote is never invented.
- Use the same PATCH route with `settlement` set to `closeGroup` or `reopen`
  and `expectedVersion`. The UI sends `pendingInvites` for confirmation.
  Only the owner can change the stage. At closure the server rechecks every
  balance and the number of active invitations in the write transaction.
  The invitation links are retired. Members can still view the statement,
  attachments and history. Reopening restores editing without restoring
  old invitations or changing balances.

### Consistency and recovery

The existing SQLite schema and all pre-existing rows survive an upgrade.
Opening an old statement writes no synthetic registrations. New settlement
events use versioned `tabup.settle.v1.<trip>.event.<version>` keys in
`app_settings`. The `closed` marker stores the current closure time. A
`void` marker prevents resubmission of a voided transfer with its old retry
key. These entries share the financial write transaction and are scoped to
the group. The first change to a legacy payment captures its prior state.
A correction keeps its ID. Voiding removes the active contribution while
retaining the snapshots in the group history.

New expenses and payments can enter the offline queue. Retries reuse the same key.
Conflicts require review or dismissal. A stale version or a changed quote
must not silently overwrite the latest statement. Catch up on queued
entries and refresh before attempting a correction, void or closure.

Version 0.12.0 can read the active amounts. It cannot enforce closure or
extend the new history. For rollback, block writes before starting that
binary and keep the complete database, including `app_settings`. Review
closed groups and client queues before re-enabling writes on a compatible
build.

## Checks

Run the regular Go, type, lint, build and unchanged HTTP suites. The store tests cover competing claims, invalid and revoked reservations, historical proportions, equal-valued splits and mode cleanup. For manual verification use a separate group in an isolated database. Record a partial payment, attach a receipt, test a stale edit in a second browser, and compare the statement before and after the invited user joins. Never run fixture generation against a shared database.
