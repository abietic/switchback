## ADDED Requirements

### Requirement: Bind project-specific verification to delivered artifacts

The operator tools SHALL bind each project to a repository snapshot, trusted verifier and required checks. Only an independently replayed frozen delivery MAY become ready for manual acceptance.

#### Scenario: A verifier or registered source changes

- **WHEN** the registered snapshot or verifier no longer matches its pinned digest
- **THEN** review stops before invoking the changed input or dispatching feedback

#### Scenario: Preview succeeds but the frozen delivery fails

- **WHEN** a Worker preview passes but the independently replayed patch fails
- **THEN** the frozen delivery fails review regardless of the preview

#### Scenario: An authorized review requests one correction

- **WHEN** one Rework is enabled and a bound delivery fails a project check
- **THEN** the operator records the intent before sending feedback targeting that Artifact and revision
- **AND** the next delivery must come from the same Task and Session and a new Run
- **AND** a second failure does not dispatch another Rework

#### Scenario: The verifier cannot run

- **WHEN** the verifier is unavailable or reports incomplete success
- **THEN** the gate stops without accepting or requesting Rework
