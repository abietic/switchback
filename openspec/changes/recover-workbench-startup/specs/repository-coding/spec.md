## ADDED Requirements

### Requirement: Recover an isolated workbench before task creation

A trusted launcher MAY recover a dedicated workbench. It SHALL preserve service ownership, capacity rules and explicit connection selection.

#### Scenario: Confirmed inactive history

- **WHEN** historical exits are attributable, fully inactive and free of account mounts, and two inspections agree
- **THEN** the launcher can retain them without treating them as live Workers
- **AND** an unverified exit, conflicting reservation or changed inventory blocks the launch

#### Scenario: The offline launcher is stale

- **WHEN** the old configuration differs from the requested release
- **THEN** the launcher selects only a complete trusted image set matching that revision and all migration bytes
- **AND** an incomplete database ledger or nonempty target blocks creation

#### Scenario: Initialization outlasts the client

- **WHEN** a dedicated VM starts but its private context is missing
- **THEN** the launcher can create the context once after checking the guest and socket identities
- **AND** it rechecks the binding before use and stops on drift or timeout

#### Scenario: Uncertain submission

- **WHEN** the original create response is lost
- **THEN** the launcher can recover only the single task matching its original request and workspace
- **AND** it cannot repost, accept or close through the recovery interface
