## ADDED Requirements

### Requirement: Bind coding work to a server-selected commit

The operator SHALL prepare a repository snapshot from a full Git commit ID. The Backend SHALL bind the configured workspace revision to that commit and verify its source digest before a new WorkerRun executes. The deployment SHALL reject incompatible source entries and stale source bindings.

#### Scenario: A checkout contains unrelated local edits

- **WHEN** the operator prepares a committed revision from a dirty checkout
- **THEN** the snapshot contains the file bytes and executable modes from that Git commit
- **AND** the untracked files and Git administration directory stay outside the WorkingCopy

#### Scenario: Source contents drift

- **WHEN** the source no longer matches the prepared digest before task execution or patch settlement
- **THEN** the Backend rejects the mismatched source

### Requirement: Replay a frozen patch independently

The replay tool SHALL check the operator-supplied Artifact SHA-256 before applying a patch to a clean export of the selected commit. The workbench SHALL retain manual acceptance for patch tasks.

#### Scenario: Verify a downloaded delivery

- **WHEN** a reviewer replays a valid patch and runs the scoped package test in a new verifier container
- **THEN** the reviewer can check the exact submitted source change and test outcome before accepting the Task

#### Scenario: Integrity mismatch

- **WHEN** the downloaded bytes have a different digest
- **THEN** replay fails and the incomplete output is removed
