# Change: Reuse repository review across projects

## Why

A Worker can report a passing build while a service boundary drops fields. Teams need a way to repeat their own checks on the patch downloaded from the Task and send failures back to the correct Run.

## What Changes

- Add a private, operator-owned repository catalog with pinned snapshots and verifier entry points.
- Support Worker-requested checks, mandatory independent replay, and at most one explicitly enabled Rework on a dedicated manual Task.
- Retain manual acceptance. Preserve the existing Task API, Workspace selection, and single-snapshot deployment model.

## Impact

- Affected specs: repository-coding
- Affected code: repository acceptance tools and operator documentation. No database or public API changes.
