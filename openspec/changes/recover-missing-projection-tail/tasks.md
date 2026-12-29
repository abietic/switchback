## 1. Stream and replica

- [x] 1.1 Verify one-shot replay, stream position and heartbeat write failure behavior.
- [x] 1.2 Check hint identity, stale connections, regressing snapshots, repeated gaps without progress and no direct state changes.

## 2. Acceptance

- [x] 2.1 Compare healthy close, missing middle and silently missing final event in the phone view.
- [x] 2.2 Document the version boundary and verify the transport and operator guidance.

## 3. Worker stream silence

- [x] 3.1 Verify bounded inactivity recovery, stale stream fencing, monotonic reads and unchanged idle positions.
- [x] 3.2 Exercise acceptance and close with neither hints nor a disconnect on a phone. Preserve healthy and hint-only comparisons.
- [x] 3.3 Check both arrival orders of a truncated acceptance response and its matching delta, including missing, conflicting and regressing receipts.
- [x] 3.4 Verify late acceptance during reads triggered by closure, silence, a leading heartbeat, a delta gap or a disconnect. Cover a queued close and another command still pending.
- [x] 3.5 Check a delayed acceptance on mobile during gap recovery, route return and manual retry. Verify command settlement before the composer changes, cursor correction bounds and concurrent receipt checks.
