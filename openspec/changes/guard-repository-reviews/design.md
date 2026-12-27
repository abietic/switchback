## Context

The operator already owns an immutable export and an isolated verifier. Each preview and delivery represents a different source tree.

## Decisions

- Bind a new project profile to explicit root-relative file rules, the current export, a finite diagnostic dictionary and a second pinned verifier. Preserve existing registrations and their output.
- Compare the union of names, executable bits and content before running candidate checks. The operator chooses where new files are allowed and which existing files must remain identical.
- Build feedback from registered identifiers, static explanations and bounded observations. Never copy arbitrary output from the tested service into a guarded reply.
- Run the additional verifier after the regular suite succeeds in test and accept modes. Each named fault needs a healthy control, evidence that the fault was applied, behavior during failure, confirmation of restoration and a recovery check. The trusted verifier owns sandboxing and cleanup.
- Keep the same one-correction budget and manual decision. No application database or schema changes.

## Risks and recovery

A verifier remains trusted code. It must control external dependencies and isolate its processes from candidates. Reject incomplete or stale evidence before dispatching feedback. Use a new project key for changed policy. Old keys still work without the opt-in rules.
