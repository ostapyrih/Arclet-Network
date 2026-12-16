# Private profile visibility reset (operator runbook)

A reset is a display baseline, not a deletion. It leaves original launch and
session reports in developer analytics, the achievement in console sync, and all
saves, library items, profile links and account credentials untouched. Only the
chosen account's My Profile reads consult the baseline.

## Apply once

After migration 037 is deployed, use the authorized private database maintenance
path. Verify both the target account ID and its **exact** nickname from the
approved support request, then verify the exact test achievement's game and code
for that account. Do not match by display title or run a blanket achievement
update. Do not rerun after success without fresh approval: it advances the launch
and session baseline to include everything then present.

Use a parameterized query with the four verified values, inside a transaction:

```sql
SELECT profile_apply_history_baseline($1::bigint,$2::text,$3::text,$4::text);
```

The function raises an error if either the account or the exact achievement is
not found, and must not be re-run against a replacement account. Its account lock
serializes with Arclet's sync writers; no clients can call it through the API.
Inspect the matching metadata rows and compare the affected profile only, then
commit. The account may still see unrelated achievements after the reset.

Previously reported sessions stay out of Profile even if the same session is
retried or its minutes are corrected. Offline sessions never received before the
reset are indistinguishable from new reports; they can appear on first sync. If the owner has unsynced test
sessions, let the console sync them before applying the baseline.
Repeated or lower achievement progress keeps its old revision and remains hidden.
An actual increase creates a new revision and may show again. Completed awards
are monotonic and identical unlock reports do not restore them.

## Undo

If reversal is authorized, delete only the verified account's baseline row.
The test-achievement masks for that same baseline cascade; original reports were
never deleted.

```sql
DELETE FROM profile_history_baselines b
 USING accounts a WHERE b.account_id=a.id AND a.id=$1 AND a.nick=$2;
```
