## ADDED Requirements

### Requirement: Report progress on the authorized stream

A live Frontier SSE stream SHALL report its starting position or last successfully flushed durable delta at each heartbeat. The hint MUST NOT carry an SSE ID, advance cursor or version, expose content, or cross the viewer's authorized View.

#### Scenario: Replay is still in progress

- **WHEN** the durable store has later deltas than the batch flushed to this connection
- **THEN** the heartbeat reports only the flushed position and does not change the next replay query

### Requirement: Detect a missing tail

A heartbeat SHALL trigger snapshot recovery only when a valid current-stream hint for this View and epoch leads the trusted cursor. The client MUST NOT use a hint to advance state, confirm a pending command or replay a user action.

#### Scenario: The last cleanup frame was lost

- **WHEN** the phone shows `Draining` and a later heartbeat reports the unseen final cursor
- **THEN** the draft stays read-only during recovery and the client reconnects at the validated snapshot position

#### Scenario: A heartbeat recovery snapshot would rewind the replica

- **WHEN** the returned cursor or projection version is lower in the same epoch
- **THEN** the client stops automatic recovery before applying data or command receipts and permits manual retry

#### Scenario: A successful snapshot did not advance the trusted position

- **WHEN** the replacement stream reports another gap before the replica advances
- **THEN** automatic recovery stops and the client reports a connection error

#### Scenario: No evidence of loss

- **WHEN** hints are absent, invalid, stale, foreign or match the applied position
- **THEN** no additional read or reconnect is caused by those hints

### Requirement: Reconcile an observed acceptance after an ambiguous HTTP result

With an active subscription, Worker detail SHALL request one receipt check when an acceptance response is ambiguous and a committed delta binds the pending client ID to a server command ID. It MUST NOT settle the pending command from that delta alone, poll on repeated observations or repeat the submission.

#### Scenario: The delta and response failure arrive in either order

- **WHEN** both observations are present even though the stream keeps sending current heartbeats
- **THEN** the page can show the projected Task state and checks the receipt with the original client ID, clearing the pending indicator only on a validated match

#### Scenario: Incomplete evidence

- **WHEN** the response is lost without a matching delta, or the matching delta arrives while HTTP is still pending
- **THEN** neither observation alone triggers the receipt check and ordinary recovery remains available

### Requirement: Check silent Worker streams independently

A Worker detail page SHALL use a stream-scoped inactivity deadline to request an authoritative snapshot if the connection stays open without validated durable progress or a matching heartbeat. The deadline MUST NOT commit data, infer a missing event, resolve a command or resend an action.

#### Scenario: Acceptance and heartbeats are both filtered

- **WHEN** an acceptance is pending and the current Worker stream has stayed silent for three default heartbeat intervals
- **THEN** the client fences that stream and requests a snapshot with pending client IDs, retaining the old state until validated reconciliation

#### Scenario: Cleanup was lost after the normal close read

- **WHEN** the close snapshot still shows a draining runtime and the new stream delivers neither the final delta nor a usable heartbeat
- **THEN** the independent check can update runtime diagnostics without a reload, keeping the draft read-only and rejecting same-epoch cursor or version regression before applying receipts

#### Scenario: The silence check returns conflicting receipts

- **WHEN** a second read reconciles a command ID but returns an older epoch or a lower cursor or version in the committed epoch
- **THEN** recovery stops without replacing data or settling the pending command

#### Scenario: The outcome of a user action is unknown

- **WHEN** the stream times out with an unresolved command and the same authorized action, scope and revision survive the check
- **THEN** reconnecting blocks submission, and only an explicit retry after reconnect may reuse the original intent and key

#### Scenario: An idle older peer emits only comments

- **WHEN** consecutive silence checks return an unchanged position
- **THEN** the client backs off without busy polling, resets after validated activity, and cancels old deadlines when a stream is replaced or the page leaves

### Requirement: Keep Worker detail live when a command settles during a refresh

When the pending IDs shrink to a strict subset of the requested IDs, the client SHALL discard the obsolete snapshot and read with the remaining IDs. This applies to Worker detail reads on return to a cached session, manual retry, closure, silence, a continuity gap, server resync, disconnect or a receipt check. A new or substituted ID MUST NOT qualify for this recovery.

#### Scenario: A late acceptance response completes during the read

- **WHEN** the acceptance delta and HTTP response match after the read starts but before it returns
- **THEN** the client uses the queued close read if present, otherwise it starts one replacement read
- **AND** the replacement checks the latest committed position, preserves unconfirmed commands and never resends them

#### Scenario: The same Worker opens again

- **WHEN** a matching acceptance settles during the first read on return or during manual retry
- **THEN** the client does not reset manual recovery again
- **AND** a queued close read retains its automatic transport retry policy, otherwise the replacement makes a single attempt
- **AND** a valid snapshot resumes the stream from its own cursor

#### Scenario: The server reports a gap

- **WHEN** a current control advertises a head ahead of the trusted Worker cursor
- **THEN** a replacement MUST NOT roll back that position or apply receipts from an older snapshot
- **AND** a correction of a future cursor in the same epoch cannot go below the advertised head

#### Scenario: A close read takes over during a cursor correction

- **WHEN** the server advertises a lower head in the same epoch and the pending IDs shrink before the resync read returns
- **THEN** the close read uses the remaining IDs and retains the current correction bounds even if it takes over a pending transport retry
- **AND** the client reconnects at the corrected position without an extra read

#### Scenario: Another command settles during receipt lookup

- **WHEN** a follow-up settles before the acceptance receipt check can commit
- **THEN** the check discards the old response and finishes with the remaining IDs
- **AND** a missing receipt leaves acceptance pending without another lookup on current heartbeats
