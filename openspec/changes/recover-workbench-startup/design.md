## Context

The operator controls a dedicated Engine, a separate evaluation VM and a reviewed release. Only the operator can identify the correct VM, supply the complete Engine inventory or attest to old deployments.

## Decisions

- Keep evidence collection and side effects separate. The trusted adapter owns the lock, admission checks, build receipts, immutable inputs and exact service bindings. Inspect twice and fail on change. There is no cleanup of historical objects.
- Identify old, inactive containers from full IDs and exit metadata. Account mounts and unresolved allocations always block. A historical database in a different deployment can retain a previously audited terminal record. Require an explicit database-bound pin and lifecycle evidence. Never discount reservations in the current database or update a quota.
- Derive the complete ordered migration set from release files. Resolve a launcher hint to the requested revision using trusted, role-specific image identities. Do not mutate the original bundle. Recheck the staged migrations, applied ledger and readiness before submission.
- Reconcile a single VM start under a deadline. After validating guest, isolated socket and instance ownership, create only the missing private context. Never change the default configuration or overwrite a conflicting entry. Read back even after an uncertain write.
- A failed create response may already represent a committed task. Recover only a unique matching receipt from the same dedicated stack. No retry or automatic acceptance.

## Rollback

Remove the opt-in launcher calls and retain the diagnostic CLI. No schema or service changes are required.
