## Delivery evidence

A successful flush proves only local progress. Stream order lets the client compare a later position with what it has committed. A database head could be ahead of the current replay batch, and a timer cannot distinguish an idle View from lost data.

Send `projection_heartbeat` alongside the existing comment, without an SSE ID. Only the already authorized View identity, epoch and flushed cursor are needed. This reuses the existing tick without another database read or retained payload. Old EventSource listeners ignore the optional event.

## Recovery

Compare only on the current connection for the same View and epoch. A strictly greater cursor closes the current stream and requests a snapshot. If a successful snapshot leaves the replica at the same trusted position, the next gap stops automatic recovery. Retryable transport errors use the existing backoff policy. The retry interval defaults to one second and doubles up to 30 seconds.

A heartbeat cannot justify rewinding a replica. Check both cursor and version before committing a same-epoch recovery snapshot. A partial advance is useful because replay can fill the rest. A new epoch or explicit server resync may reset the cursor. Inspect the connection, hint, detail GET and replacement cursor separately. A path suppressing all hints as well as all subsequent deltas still needs independent inspection.
