# Reviewed expenses from TripPanel

An authenticated traveller can choose one of their existing TabUp groups, identify the payer and select participants. The payer need not participate. TabUp calculates the conversion, equal shares, cent remainder and effect on the sender’s balance using its regular ledger. A review does not add a row. Confirmation creates one ordinary expense with a TripPanel badge, visible to everyone in that group. It does not move money, invite people or grant access to travel documents.

## Operator setup

The integration is off by default. Both services need separate HTTPS origins on the same site, active sessions and the same OIDC issuer and subject for each person. Loopback origins are supported for local testing. Pairwise OIDC subject identifiers that differ across clients cannot be matched. Email is never used for matching.

| Service | Allowed peer origin | Mounted secret file |
| --- | --- | --- |
| TabUp | `TABUP_TRIPPANEL_ORIGIN` | `TABUP_TRIPPANEL_SECRET_FILE` |
| TripPanel | `TRIPPANEL_TABUP_ORIGIN` | `TRIPPANEL_TABUP_SECRET_FILE` |

Use bare origins without paths. Mount the same dedicated random secret read-only in both services, for example 32 random bytes encoded as hex. Keep identity client secrets separate. Incomplete configuration fails at startup. Enable the receiving service first. Disable the sender before removing the receiving service configuration.

For services with a protected environment file, use `TABUP_TRIPPANEL_SECRET` and `TRIPPANEL_TABUP_SECRET` in their respective private environments instead of the `_FILE` variables. Set exactly one source per service. Restrict the environment files to the service owner and avoid printing environment variables or container inspection output. Never put the value in an image, command line or client bundle.

## Contract and recovery

- Only the configured browser origin can submit a credentialed cross-origin request to `POST /api/trippanel`. The browser supplies the existing TabUp session. A short-lived signed payload from TripPanel binds the operation to both origins, issuer and subject. Keep request bodies out of proxy logs.
- `check` uses opaque references and `list` returns the current account's groups and participant choices. `quote` takes a generic category, date, amount, currency and TabUp selections. No booking titles, passenger list, tickets, notes or TripPanel URLs are copied.
- `confirm` validates the review against the current group version, access, members, date, amount, payer, allocation and conversion. A closed group or a change requires a fresh choice or review. A group member may edit the resulting expense subject to TabUp's normal permissions.
- The expense, splits, source marker and original amount are saved in a single SQLite transaction. The existing `app_settings` namespace stores an opaque source reference and a receipt under `tabup.trippanel.v1.`. Retain that namespace when restoring TabUp. Do not restore only the expense rows. No schema change is needed.
- Retrying returns the same receipt, even across groups or browser sessions. Editing the expense marks the receipt as edited. Deleting the expense or group leaves a deduplication marker and removes the receipt details. A sender who lost access cannot open the expense through the bridge.
- After an interrupted response, check the receipt before any new review. Reconnecting does not replay a confirmation. TripPanel's source amount and TabUp's ledger can be corrected independently.

See [payments and expenses](LEDGER.md) and [sync and recovery](SYNC.md).
