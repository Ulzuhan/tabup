# Group workspace

The authenticated home page reads a user's groups and shows their own balance in each group's currency. The existing `/trip/:id` view, invitation links, exports and write endpoints are still available. The workspace does not move money.

## Reading a balance

- `GET /api/groups` reads a consistent SQLite snapshot of trips owned by this account or accessible via `trip_access`. A participant name alone grants no access. Queries are batched across visible groups. The response includes group labels, member names, personal preferences, amounts, counts and five recent movements. It does not contain receipt files, notes, email addresses, exchange rate metadata from other users' recurring costs or personal budgets.
- The loader rebuilds expense splits in the same order as the full ledger and calls the existing cent-based balance functions. A positive personal balance is a receivable. A negative one is a debt. A null balance means the reader has no assigned seat. `groupOpen` distinguishes a personally settled member from a fully settled group.
- The client sums debts and receivables separately, by currency, across all of the user's groups. Search, archiving and filtering do not change these totals. A group with an estimated rate is marked. The detail panel includes priced writes still in the local queue and flags pending conversions. The overview only shows confirmed server amounts.
- `GET /api/groups?before=<cursor>` fetches up to 30 more movements. Treat the cursor as opaque. Each page checks access again. Entries are ordered by descending date and unique kind-prefixed ID so matching timestamps are stable. The complete history remains in the group.
- Reads of the overview and private costs use the account ID returned by the session and check the matching `X-TabUp-Account` response header on cached results. It is a consistency check. The server authorizes access through the session. The drawer checks `youAccount` before using a group snapshot.
- The drawer and full ledger share the expense and settlement editors. They retain the same receipt checks, client IDs and retry rules. After a successful queue flush, subscribed views refresh the affected account and groups even when a different view initiated the replay.

## Personal settings and compatibility

`PATCH /api/trips/{id}/preferences` accepts explicit assignments of `pinned`, `archived` and `cover`. Covers are a fixed list of local illustrations. An empty string restores the default. Creating a group may set a cover for its creator. Archiving clears a pin and leaves ledger entries, membership, quota and other readers' preferences unchanged. Layout and masking choices are scoped to the current account on the device.

`PATCH /api/recurring/{id}/pause` takes a boolean `paused` for a cost belonging to the current account. Pausing suspends projections and resuming restores the original schedule. The cost, exchange rate and end date remain intact. This is a planning feature. It does not cancel a bank charge or record historical billing events. Monthly equivalents are aggregated by original currency, with annual amounts rounded at the aggregate. Recurring costs are absent from group payloads.

The existing `app_settings` table holds the optional `tabup.groups.v1.` and `tabup.pause.v1.` keys. Group settings are scoped by encoded user ID and group ID. Pauses use the unique personal cost ID and are authorized via its owner. Removing the underlying records also removes their settings. No schema migration is required. Version 0.10.0 ignores the new keys, so while running that version the personal archive, pins, covers and pause indicators are unavailable and its projections do not account for pauses. Group entries and recorded payments remain readable.

## Review

Run the Go tests and HTTP suites described in [GO-PORT](GO-PORT.md). The group tests cover cursor pagination, per-user visibility, unassigned members, private costs, explicit preferences, removal and account exports. Before release, run the usual deployment rehearsal on a disposable database, including a return to the prior version. Use a partially settled group and a group with an uneven cent split as reference cases.
