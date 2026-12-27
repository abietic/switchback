## ADDED Requirements

### Requirement: Enforce project-specific guardrails consistently

A guarded project SHALL validate file boundaries against its registered source and disclose only approved diagnostics. Every successful test or acceptance replay SHALL include complete evidence for each registered fault scenario.

#### Scenario: Protected input changes

- **WHEN** a candidate changes a protected file, its mode or the allowed set of paths
- **THEN** the operator reports a failed check before running candidate programs
- **AND** a permitted correction can target that exact rejected delivery

#### Scenario: A dependency fails

- **WHEN** healthy checks pass and observed behavior during an injected outage violates the project policy
- **THEN** the preview or independent review fails with a bounded registered diagnosis
- **AND** no untrusted message or service log is forwarded

#### Scenario: Probe missing or environment left dirty

- **WHEN** a required probe is missing, belongs to a different source or cannot confirm injection and restoration
- **THEN** the controller stops without requesting a correction or approving delivery

#### Scenario: Reuse and old registrations

- **WHEN** a guarded review is resumed with a changed policy or verifier
- **THEN** it cannot reuse earlier evidence
- **AND** unguarded projects continue to use their existing registration and review contracts
