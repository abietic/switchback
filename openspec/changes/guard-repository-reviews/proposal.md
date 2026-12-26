# Change: Guard repository checks before requesting corrections

## Why

A passing happy path can hide behavior during an outage. A static verifier can also compare against the wrong revision of a test. Manual inspection of raw logs and manual edits to feedback make the result hard to repeat.

## What Changes

- Let a trusted operator opt a project into a pinned file policy, safe diagnostic messages and an external fault verifier.
- Use the same checks in project preflight, Worker previews and independent delivery replay.
- Treat inconsistent results and unconfirmed fault setup or rollback as operator errors. Keep final acceptance manual.

## Impact

- Affected specs: repository-coding
- Affected code: private catalog CLI, review controller and operator runbook. Existing profiles, Gateway and Task protocols remain compatible.
