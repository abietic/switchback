Sections 1–4 cover the v2 foundation. Section 6 implements the v3 amendment approved on 2026-09-13. The [implementation record](../../../docs/history/observability.md#9-月-13-日的实施顺序) explains why late model observations require separate immutable frames.

## 1. Reconstructable source evidence

- [x] 1.1 Seal versioned complete Turn/model source JSONL through finalizer without changing legacy Trace bytes.
- [x] 1.2 Verify round-trip, deterministic model ordering, provenance, checksum, missing-source and credential-marker behavior.

## 2. Durable source jobs

- [x] 2.1 Add activation/exclusion/job migration and bounded discovery with exact source requests.
- [x] 2.2 Implement database-clock leases, stale completion fencing and authoritative source loading.
- [x] 2.3 Verify real PostgreSQL activation races, commit-before-enqueue recovery, restart and concurrent claim behavior.

## 3. Immutable Langfuse projection

- [x] 3.1 Build schema-namespaced immutable Run/Turn/model/event IDs and full-content batches with pre-HTTP credential checks.
- [x] 3.2 Verify source-scoped readback, duplicate replay, later Turns, late old-batch safety and lossless real-service JSON transport.

## 4. Execution independence

- [x] 4.0 Retain a Backend-only generation-bound token scanner across transient input cleanup and restart; registry failure degrades observation only.
- [x] 4.1 Freeze source snapshots from applied journal evidence in settlement and remove synchronous projection calls.
- [x] 4.2 Run independent cancellable background projection with bounded retries and safe blocked diagnostics.
- [x] 4.3 Make invalid/disabled observability configuration nonfatal and remove Backend Compose startup coupling.
- [x] 4.4 Verify runtime settlement/next-turn independence, document operations and distinguish fixture from live acceptance.

## 5. Completion gates

- [x] 5.1 After v3 tasks, run strict OpenSpec, focused/race/short-suite and non-skipped real PostgreSQL gates, preserve v2 evidence and resolve independent review findings.
- [x] 5.2 Pass v3 real Docker/Langfuse smoke, 20 healthy/outage pairs, restart/fault/cleanup gates with continuous evidence; do not mark complete from fixture-only or uncollected results.

On 2026-09-26, the controlled ACP and model run used real Docker and Langfuse. It passed cold smoke, 20 healthy/outage pairs, both connected-but-unanswered faults, restart, readback of six recovered sources and cleanup. Two earlier attempts failed during the matrix and preflight respectively. The same day's short suite had 1,519 passes and one Assistant `policy_revision` failure. The race and PostgreSQL suites passed with 575 and 594 tests and subtests, respectively.

On 2026-09-28, the Assistant HTTP test used a stable date and checked model errors explicitly. The short suite (1,520), race suite (643) and PostgreSQL suite (594) passed without skips. Migration, protocol and strict OpenSpec checks passed. The controlled report was revalidated with unchanged runtime inputs. These results cover the projection component only. Live Codex, external providers, YHC and the full platform observability gates require separate runs.

## 6. Immutable model supplements — approved v3 amendment

- [x] 6.1 Implement independent run/turn/model frames, fixed v3 compiler, original-scope frame/wire scan receipts and immutable duplicate/conflict rules.
- [x] 6.2 Add additive candidate/publication/job/Run-activation/exact-request persistence with database-clock fencing and real PostgreSQL tests; protect published objects from existing orphan cleanup.
- [x] 6.3 Route model facts through one application receiver before Turn waiters and atomically persist receipt with journal Apply, preserving historical start correlation, idle/replay handling and rejection cursor progress.
- [x] 6.4 Seal Run/Turn basis beside the first frozen evidence-input checkpoint transaction, independently of legacy model completeness and without modifying checkpoint JSON.
- [x] 6.5 Require proven exact durable fencing for registry cleanup across ordinary terminal/failure/restart paths; preserve forced-stop missing-proof diagnostics and avoid remote-dependent token retention.
- [x] 6.6 Publish verified immutable fragments and export/read back v3 objects through independent bounded workers, including parent waits, crash windows, wire-proof checks and late-batch invariance.
- [x] 6.7 Wire v3-only background execution, disable v2 automatic work, implement internal exact historical selection and version-bound coverage, and document safe disabled rollback.
- [x] 6.8 Add deterministic barrier-based settlement/idle/next-Turn/replay integration coverage, legacy byte invariance and scanner-cleanup recovery without HTTP dependencies.
- [x] 6.9 Adapt controlled physical fixtures and v3 exact-set verifier; implement continuous service/fault/restart/residue evidence collection before running the completion gates.

### Verification of the amendment

- PostgreSQL tests covered immutable replay and conflict, leases, atomic journal acceptance, rollback, concurrent first freeze, late callbacks and cleanup of unpublished objects. Published objects survived cleanup.
- The exporter blocked corrupted fragments and retried transient failures. A deadlock between terminal Apply and duplicate replay was reproduced and fixed. The regression covered 30 top-level PostgreSQL tests and 25 subtests without skips.
- Three race-enabled runs against PostgreSQL covered settlement, the next Turn, preserved v2 bytes and cleanup after failure. The tests used controlled inputs. No user history was selected or exported.
