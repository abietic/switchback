## Delivery evidence

A successful flush proves only local progress. Stream order lets the client compare a later position with what it has committed. A database head could be ahead of the current replay batch, and a timer cannot distinguish an idle View from lost data.

Send `projection_heartbeat` alongside the existing comment, without an SSE ID. Only the already authorized View identity, epoch and flushed cursor are needed. This reuses the existing tick without another database read or retained payload. Old EventSource listeners ignore the optional event.

## Recovery

Compare only on the current connection for the same View and epoch. A strictly greater cursor closes the current stream and requests a snapshot. If a successful snapshot leaves the replica at the same trusted position, the next gap stops automatic recovery. Retryable transport errors use the existing backoff policy. The retry interval defaults to one second and doubles up to 30 seconds.

A heartbeat cannot justify rewinding a replica. Check both cursor and version before committing a same-epoch recovery snapshot. A partial advance is useful because replay can fill the rest. A new epoch or explicit server resync may reset the cursor. Inspect the connection, hint, detail GET and replacement cursor separately. A missing heartbeat proves no gap. A Worker page can still check the transport independently when a downstream connection stays open without useful traffic.

## Silent Worker connections

Start a per-stream deadline on the Worker detail page. Allow three default heartbeat intervals (45 seconds) for a validated hint at the current position or a committed durable advance. Only those signals renew the deadline. A leading hint still triggers immediate gap recovery. An open socket, invisible SSE comments, duplicates, transient text or malformed events cannot vouch for the replica.

At expiry, fence the old stream and use the existing snapshot coordinator, including pending command IDs, retry handling and access checks. Never infer acceptance, closure or loss from elapsed time. Reject an older epoch or a same-epoch rewind before applying receipts, including a second read after a receipt conflict. Check every automatic Worker snapshot against the latest committed position, including a queued close read. Only the current server resync can correct a future cursor. Within the same epoch the server must advertise a lower head, and the new cursor must reach at least that head. A control announcing a gap ahead cannot authorize a rewind. A newer epoch can start with a lower cursor. Keep an unresolved retry across a reconnect only for the same pending command, scope, action and authority. Reconnecting disables submission. An unchanged snapshot is normal on an idle connection to an older server. Back off successive checks without progress to 90 and then 180 seconds. Restore 45 seconds after progress or a valid current hint. A background tab may run timers late. Other views retain their previous behavior.

## Acceptance with a lost HTTP response

The stream may be healthy even if the acceptance response ends in the middle of its JSON body. A committed delta can advance the badge while the command still lacks confirmation. When both a nondefinitive submission failure and a matching client/server ID pair have arrived, in either order, the Worker page asks the snapshot coordinator for the receipt once. A read already covering the pending ID suffices. Keep pending state when the receipt is missing. Apply the usual identity, conflict and position checks before clearing it. Do not issue another command or poll on each heartbeat.

## Commands settled during a read

A Worker replica can outlive its route. A late response can settle a command during gap recovery, the first read on return or a manual retry. Discard the stale snapshot. Read again only if the remaining IDs form a strict subset of those requested. A close read can replace the stale read or its transport retry. In either case keep the interrupted resync control and capture the current command IDs. A queued close read keeps its existing transport backoff. Without a queued close, the replacement for an initial or manual read makes a single attempt. Neither path repeats a manual reset or submits a command.

If a follow-up settles during an acceptance receipt check, finish the check with the remaining IDs. A valid response without a receipt ends the check and leaves the acceptance pending.
