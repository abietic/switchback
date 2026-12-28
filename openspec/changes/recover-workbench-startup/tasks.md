## 1. Host startup

- [x] 1.1 Validate historical occupancy and capacity twice under the caller's Engine lock.
- [x] 1.2 Resolve one pinned release and check the complete migration ledger.
- [x] 1.3 Bound VM initialization and restore a missing private Docker context with readback.
- [x] 1.4 Confirm an uncertain submission without sending a second request.

## 2. Verification

- [x] 2.1 Exercise safe recovery, blocked states, drift and ambiguous commands without credentials.
- [x] 2.2 Document the host contract and verify the diagnostic CLI remains read-only.
- [x] 2.3 Verify a stale applied idle expiry against its original receipt and reject ambiguous evidence or drift.
