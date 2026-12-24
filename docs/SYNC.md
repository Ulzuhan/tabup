# Group sync and recovery

[Group workspace](GROUPS.md) · [Payments and expenses](LEDGER.md)

## What a member sees

Open a group online once on each device. The cloud button shows the time of the last
successful check. When TabUp uses a saved copy or a check fails, a notice replaces the
button. Balances in the group can include pending entries. The home totals include only
confirmed entries. Foreign amounts awaiting conversion and drafts under review stay out of
the balance.

A submitted expense or payment can wait on the originating device. Sign in with the
same account in the same browser profile, open TabUp and reconnect. Leave the page open
until sync finishes. Other devices see the entry after the server accepts it. A blocked
draft can be reviewed individually, downloaded as a text summary, or discarded locally
after confirmation. Text summaries are unencrypted and can include private notes.
They contain no receipt photos or internal identifiers. Hiding the amounts in the home
view also hides amounts and notes in its sync sheet and disables the download there.

An unsaved form lives in memory. Closing the form, clearing site data, losing the device
or browser storage eviction can lose local work. The application shows a warning when
it cannot read the local queue. If saving fails while the browser restricts storage,
keep the form open, reconnect and retry. Edits, voids, corrections, group closure and
receipt uploads require connectivity.

## Checking for changes

- An open, visible ledger checks about every 10 seconds. The group overview checks every
  18 seconds. Focus, returning to the page, reconnecting and confirmed writes prompt
  earlier checks. The active tab listens for changes from its peers. A background page
  can be suspended by the browser.
- The session and current membership determine access to each read and write. The
  `X-TabUp-Account` header binds the request to the account expected by the page.
  A mismatch expires the view. Sending this header alone grants no privileges.
- `GET /api/groups` and `GET /api/trips/{id}` accept `X-TabUp-Revision`. Use `*` to
  start and then echo the opaque value from the last complete response for that account
  and path. An authorized match returns 204 with the same revision. Keep the in-memory
  body. A client without that body needs a full read. Existing clients can omit the
  header. Activity pagination follows its existing cursor contract.
- A read revision covers the reader's view, including their preferences. In a ledger
  it includes membership, visible comment counts and the owner's active invitation
  count. Financial writes use their existing numeric `expectedVersion`. Newer reads
  supersede older requests. A transport error leaves the last readable view marked
  stale. A denial removes it.
- In an expense editor, TabUp compares the original, the user's edits and the current
  expense. Changes to separate fields can be combined. A clash requires a choice.
  Amount, currency, date, payer and split are kept together. Review the combined
  result before explicitly saving against the new version. Deleted entries and closed
  groups cannot be overwritten. A further edit invalidates the previous choice.

## Write queue

1. TabUp stores the submitted fields, author, group and client ID in IndexedDB
   (`tabup`, version 1, `pending-writes`). It waits for the local transaction to
   complete. A first online attempt can still proceed if storage is blocked, but
   no offline success is reported without a durable write. Legacy rows without
   an author stay untouched. Rows with an author from 0.13.0 keep their original ID.
2. A read-write transaction claims one entry for up to 48 seconds. Both its generation
   and lease token must match before the sender can finalize it. Tabs signal each other
   through BroadcastChannel without sending form data. A later pass can take over an
   abandoned lease. The server deduplicates simultaneous requests with the same key.
3. A retry checks the live group with `X-TabUp-Fresh: 1`. An existing author receipt
   acknowledges a lost response. The client checks the group, current access, closure
   and participants. Independent expense creations in one pass can share that read.
   Every write is authorized again on the server. A payment waits for its prerequisites
   and checks their receipts and the expected version. A changed balance or conversion
   requires review.
4. Temporary failures back off up to two minutes. The user can retry from the status
   sheet. A 401 keeps drafts for the same account. A 403 or 404 suspends delivery.
   After reinstatement, run a manual check and review the draft before sending.
   Server rejection during an initial edit keeps the form available. A queued
   rejection stays visible for recovery.
5. A deleted expense leaves a digest of its opaque client ID under the group's existing
   `tabup.settle.v1.<trip>.removed.` prefix, in the same SQLite transaction. A voided
   payment uses the existing void marker. Neither can be recreated by retry. A fresh
   check can signal a retired key via `X-TabUp-Retired`. The write endpoint also
   rejects it. Restoring an expense intentionally creates a fresh key. No schema
   migration is needed. Deletions predating these markers cannot be reconstructed.

## Offline copies and release checks

On a controlled page, TabUp requests a full response (`X-TabUp-Revision: *`)
and carries its in-memory revision in `X-TabUp-If-Saved`. The v6 worker forwards
the revision only if it has the matching response for that account. Older workers
can store an empty 204 as the new group, so they continue to receive full responses.
A new worker can take control before React mounts. The page checks the current
controller as well as future controller changes to fill any missing offline files.

The v6 service worker keeps a shell and the last authenticated reader's snapshots in
separate caches. It only retains the home, ledger and recurring-cost pages and their
matching, unpaginated read endpoints. Photo bytes, payment instructions, invitations,
comments, settings, administration, authentication endpoints and exports are outside
this allowlist. A saved group can contain names, notes, receipt references and amounts.
Use a trusted browser profile. Access revocations require contact with the server to
take effect on a disconnected device.

A network failure, timeout response or 5xx can fall back to a marked saved response
for an ordinary read. An offline app with a controlling worker can explicitly
request a local read with `X-TabUp-Cached-Only: 1`. The worker validates the reader
before returning a saved response. Fresh delivery checks never accept that fallback. A 204 leaves
the saved body in place. Signing out, a change of account or a 401 clears authenticated
copies. A revoked group invalidates its pages, data and saved summaries. The queue
remains separate. The worker never sends writes.

For a release, compare the exact contents and response headers of `/sw.js` on the public
host and at the origin. Check a browser already controlled by v5 and one with a clean
profile. An existing tab must load the new application before it uses the new queue
logic. Exercise a queued entry, an interrupted confirmation and a real offline reload
with test accounts. For the transition test, keep serving the previous worker
while loading the new interface. Wait for a foreground refresh on an unchanged
group, disconnect and reload. Confirm that the group opens, then update the
worker, stop the server and reload again. Both views should retain the entries.

In Firefox, check for a navigation that starts with the previous controller and
finishes with a different active worker. On an authenticated first visit the
page also contacts the active worker. It can then claim the page and fill any
gaps in its local copy. If the controllers still differ after a confirmed
read, the page sends its revision to the active worker. A mismatch triggers
an authenticated read of the same resource, including after a queued write.
Confirm that a read started before delivery cannot mask the update. Stop the
server and verify that the first offline reload shows the original entry and
the confirmed expense exactly once. Repeat with a payment and a lost response.
Test sign-out while the controllers differ. The active worker must also drop
its private snapshots.

Keep the full SQLite database, including `app_settings`, and receipt
files together. If a rollback to 0.13.0 is required, suspend writes while validating
the old client and recovering pending entries. That version can read the data but
cannot enforce the new deletion markers or the new queue rules.
