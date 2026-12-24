# Group ledger

The trip page and the overview drawer use the same React editor and write queue. The entry URL can contain a tab, an expense ID or a participant ID. A draft stays in memory. Browser Back and Escape protect dirty input. A committed expense can be selected directly through the URL.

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

## Checks

Run the regular Go, type, lint, build and unchanged HTTP suites. The store tests cover competing claims, invalid and revoked reservations, historical proportions, equal-valued splits and mode cleanup. For manual verification use a separate group in an isolated database. Record a partial payment, attach a receipt, test a stale edit in a second browser, and compare the statement before and after the invited user joins. Never run fixture generation against a shared database.
