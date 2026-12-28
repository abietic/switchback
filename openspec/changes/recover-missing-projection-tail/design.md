## Delivery evidence

A successful flush proves only local progress. Stream order lets the client compare a later position with what it has committed. A database head could be ahead of the current replay batch, and a timer cannot distinguish an idle View from lost data.

Send `projection_heartbeat` alongside the existing comment, without an SSE ID. Only the already authorized View identity, epoch and flushed cursor are needed. This reuses the existing tick without another database read or retained payload. Old EventSource listeners ignore the optional event.

## Recovery

Compare only on the current connection for the same View and epoch. A strictly greater cursor triggers the existing fenced, bounded continuity recovery. Only a validated snapshot or delta may advance state. Inspect the connection, hint, detail GET and replacement cursor separately. A path suppressing all hints as well as all subsequent deltas still needs independent inspection.
