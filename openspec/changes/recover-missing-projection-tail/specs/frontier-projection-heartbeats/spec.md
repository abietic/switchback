## ADDED Requirements

### Requirement: Report progress on the authorized stream

A live Frontier SSE stream SHALL report its starting position or last successfully flushed durable delta at each heartbeat. The hint MUST NOT carry an SSE ID, advance cursor or version, expose content, or cross the viewer's authorized View.

#### Scenario: Replay is still in progress

- **WHEN** the durable store has later deltas than the batch flushed to this connection
- **THEN** the heartbeat reports only the flushed position and does not change the next replay query

### Requirement: Detect a missing tail

The client SHALL request bounded snapshot recovery only when a valid current-stream hint for this View and epoch leads the trusted cursor. It MUST NOT apply a hint as data, confirm a pending command or replay a user action.

#### Scenario: The last cleanup frame was lost

- **WHEN** the phone shows `Draining` and a later heartbeat reports the unseen final cursor
- **THEN** the draft stays read-only during recovery and the client reconnects at the validated snapshot position

#### Scenario: No evidence of loss

- **WHEN** hints are absent, invalid, stale, foreign or match the applied position
- **THEN** no additional read or reconnect is caused by those hints
