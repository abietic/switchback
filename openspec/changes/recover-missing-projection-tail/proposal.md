## Why

An SSE intermediary can lose the last delta after a successful server flush. With only comment heartbeats left, EventSource reports neither a gap nor a disconnect. A Worker page can keep showing `Draining` after cleanup.

## What Changes

- On the existing heartbeat tick, include the position flushed on this connection in an optional, id-less event.
- Recover through the existing snapshot coordinator when that position proves the current replica is behind. Preserve the normal post-close read.

## Capabilities

### New Capabilities

- `frontier-projection-heartbeats` detects a missing tail without waiting for another durable change.

## Impact

Frontier SSE and the production Web client. No changes to authorization, durable schemas, replay storage or command decisions. Older peers retain existing behavior.
