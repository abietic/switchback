# 读取和接入 Argus 评审

在 Worker 详情中先选产物和版本。报告显示「Argus 独立审核」，补丁显示「Argus 代码评审」。用「刷新审核状态」图标重读当前产物的回执。未读到回执、正在重试、评审认为需要返工各有不同含义。是否[验收交付](../guides/delivery.md#验收或返工)仍由发起人决定。

| 要接入的结果 | 对应入口 |
| --- | --- |
| 可信审核方已完成报告评审 | [按当前交付写入回执](#record-an-external-report-review) |
| 同一 Task 有多份报告 | [按系列核对版本](#named-report-versions) · [自动审核报告](#automatic-local-argus-review) |
| 已独立检查冻结补丁 | [挂载只读评审目录](#read-independent-argus-patch-observations) |
| 需要随交付自动检查补丁 | [自动静态评审](#run-automatic-static-patch-reviews) · [离线复测](#reproduce-a-crash-and-targeted-rework-offline) |

## Record an external report review

Apply migration `000028` before starting a Backend build that includes review feedback. Enable result recording on the local Backend with `SWITCHBACK_DELIVERY_REVIEW_TOKEN_SHA256`. Set it to the lowercase SHA-256 of a randomly generated 32-byte bearer token. Provision the token itself to the trusted reviewer adapter and keep it outside the repository, Worker image and browser. The Compose deployment passes the digest to the Backend.

Send the verified reviewer result to `POST /api/v1/tasks/{task_id}/delivery-review` with `Authorization: Bearer <token>`. The adapter verifies the frozen Argus inputs and stores the complete result and provenance. It supplies the exact delivered Task revision, WorkerRun, report ID, bare report SHA-256, immutable Argus run ID, and bare SHA-256 of that review result. The Backend checks the binding against the current delivery and stores the findings within the deployment's configured tenant, actor and Workspace.

```json
{
  "schema_version": "gateway.delivery_review.v1",
  "expected_task_revision": 4,
  "worker_run_id": "run-example",
  "artifact_id": "artifact-report-example",
  "artifact_sha256": "<64 lowercase hexadecimal characters>",
  "review_run_id": "review-example",
  "review_result_sha256": "<64 lowercase hexadecimal characters>",
  "verdict": "rework_required",
  "findings": [
    {"code": "configuration-omitted", "summary": "Disclose the execution parameters used for this scenario."}
  ]
}
```

Use `passed` with `findings: []`, or `rework_required` with one to twenty findings. A successful request returns the recorded receipt. Resending the same review run and payload returns the same receipt, even after Task acceptance. A conflicting replay, stale delivery or a second result for the same report is rejected.

`GET /api/v1/tasks/{task_id}/delivery-review` returns the current Task revision and its current report's review, or `review: null`. After rework, use the new delivery to check its report. For an older result, query the exact Artifact below. The [refresh button](../../web/src/features/worker/DeliveryReviewFeedback.tsx) is labelled `Check Argus review` for screen readers. It neither accepts nor sends back a Task.

## Named report versions

Migration `000030` gives each report its own review job within a delivery.
A Worker delivering multiple reports starts its final response with the marker
on its own line, followed by a JSON array (up to 16 entries).

```text
:::switchback-reports-v1
[{"key":"A","markdown":"# Cost analysis\n..."},{"key":"B","markdown":"# Risk analysis\n..."}]
```

Keys are case-sensitive and scoped to the Task. Use the same key for revisions
of the same report. A plain Markdown response to a targeted rework inherits
the selected report's key. A named response to that rework must contain only
that key. Existing single reports retain their unnamed version history.

In the [workbench](../../web/src/features/worker/workbench/ArtifactWorkbench.tsx), choose **报告** (Report series), then **版本** (Delivery version). The series selector appears for named reports or multiple series. With multiple versions, **对照** (Compare with) lists other versions of that series in the same Task.

Each panel loads its own frozen receipt through
`GET /api/v1/tasks/{task_id}/artifacts/{artifact_id}/delivery-review`.
The response is the existing receipt when recorded. Until then it returns
`404 target_unavailable` and includes `review_status` only if the authorized
frozen report has a matching job.

The status gives the exact Artifact ID,
WorkerRun ID, SHA-256 and one of `queued`, `running`, `retrying`, `failed` or
`superseded`. The workbench refreshes active jobs while their version is
selected. Failed and superseded jobs display a status without a receipt.
On an A+B delivery followed by a B-only rework, A keeps its original version
and receipt. The latest Task result contains the artifacts from the B delivery.

To verify the full named-report workflow in the production browser and an
isolated ARM64 Worker, run the
[YHC browser acceptance with `--named-reports`](../../test/acceptance/yhcacp/README.md#named-report-browser-regression).

## Automatic local Argus review

Apply migration `000029`. Point `SWITCHBACK_ARGUS_REPORT_REVIEW_CONFIG` to an
absolute JSON file inside the Backend. Omitting `profile` selects
`lets-quant-report.v1`. To review a frozen real-market window, set
`profile` to `lets-quant-market-report.v1` and pin an Argus build and
evidence set that support that profile. The Backend rejects unknown profiles.

The Linux/ARM64 reference reviewer for this market profile was built from
[`dd05631ed8d899c947128c71fec23e83c61fd5e5`](https://github.com/abietic/argus/commit/dd05631ed8d899c947128c71fec23e83c61fd5e5)
with Go 1.26.4, `GOARM64=v8.0`, `CGO_ENABLED=0`, `-mod=readonly`,
`-trimpath -buildvcs=false`, and `-ldflags "-X main.version=dd05631ed8d899c947128c71fec23e83c61fd5e5"`.
The binary SHA-256 is `8f49856ed4f14c1316d099c312514125ddd16043ab17c239069733736cb5ef38`.

For Compose, bind-mount the configuration, Argus executable and evidence directory
read-only in a local override. The Backend starts automatic review when this
configuration is present. Use an operator-approved Argus build that provides
`report-review` and pin these exact files using lowercase SHA-256.

```json
{
  "executable": "/opt/argus-review/argus",
  "executable_sha256": "<64 lowercase hexadecimal characters>",
  "evidence_dir": "/opt/argus-review/evidence",
  "evidence_sha256": {
    "facts.json": "<64 lowercase hexadecimal characters>",
    "configured-costs.csv": "<64 lowercase hexadecimal characters>",
    "high-friction.csv": "<64 lowercase hexadecimal characters>",
    "delayed-execution.csv": "<64 lowercase hexadecimal characters>"
  }
}
```

The Backend reconciles committed `TaskStageDelivered.v1` events for current
manual deliveries in that Workspace. A Task created from a pinned repository
snapshot carries a `git-<commit>` Workspace revision (40 or 64 lowercase hex
digits). Its accompanying summary is excluded from automatic domain report
review, even if that turn generated no patch. The Backend checks the stored
Task revision identity when queuing work, opening the frozen input and
committing a result. Earlier pending jobs for such summaries become
`superseded` when reclaimed.

Existing receipts and the explicit review API
remain available. Regular report Tasks retain per-report review, including
deliveries that also carry a patch.

Each job binds its revision, WorkerRun, complete report and approved profile
digest before launching the reviewer. The
trusted subprocess receives the staged report and evidence, a fixed command,
and a minimal environment. The Backend verifies the exact result bytes and
records the receipt and job completion in the same transaction.

Preserve the Backend data root across restarts. Argus keeps its scoped immutable
results under `argus-report-review` there. An expired job claim is reclaimed
with the same request and Argus store. Changed profile, executable or evidence digests
produce a new profile identity. Restore the approved configuration to resume
a pending job bound to the previous profile. Review failures leave the delivery
available for human Rework or Accept.

### API migration checks

Select `api-migration-checks.v1` in the operator-approved Argus configuration
with a reviewer build that supports it. Pin exactly `facts.json` and
`checks.csv` for this profile. The report has a fenced CSV block with the
columns `check_id,expected,observed`. Each version receives its own receipt
bound to that frozen report.

The Linux/ARM64 reference reviewer for this profile uses Argus
[`9aaf61a54c9f303011007858a2c0c9d37a00995b`](https://github.com/abietic/argus/commit/9aaf61a54c9f303011007858a2c0c9d37a00995b).
Build it with Go 1.26.4, `GOOS=linux`, `GOARCH=arm64`, `GOARM64=v8.0`,
`CGO_ENABLED=0`, `-mod=readonly -trimpath -buildvcs=false`, and
`-ldflags "-X main.version=9aaf61a54c9f303011007858a2c0c9d37a00995b"`.
Set `executable_sha256` to `107fd9e135408501a1a86e4d9720df44d11ea2a832f6968e370dcd24233f82ce` for this binary.

### Frozen CSV table preview

A verified Markdown report can include a fenced code block with the language
`csv`. The Worker workbench and Artifact detail page display its first record as
column headers. Cells retain their strings, including leading zeroes and decimal
precision. Each version comparison pane reads its own frozen report. The CSV
source remains available next to the table.

~~~csv
Metric,Value
Evaluation sessions,244
Delayed execution difference (bp),33.69
~~~

A block up to 64 Ki UTF-16 code units, 200 data rows and 32 columns can render
as a table. Invalid or larger blocks display their source. The block uses the
existing report Artifact ID, checksum, access checks and Argus receipt.

## Read independent Argus patch observations

The **Diff** and **Files** tabs read one observation per frozen patch, including
both sides of a version comparison. The feature is off by default. It runs no
reviewer and has no Task command or report receipt write path. A user may
accept a patch even when its assessment remains `inconclusive`.

Use a private directory outside the checkout, Backend data root and Worker
mounts. Only the operator may write it. Give the Backend UID read access to
the directory and its files. Mount the directory read-only in the Backend
and set `SWITCHBACK_ARGUS_PATCH_REVIEW_DIR` to its absolute container path.
A Compose override can use the following settings.

```yaml
services:
  switchback-backend:
    environment:
      SWITCHBACK_ARGUS_PATCH_REVIEW_DIR: /opt/switchback/patch-reviews
    volumes:
      - ${PATCH_REVIEW_DIRECTORY:?}:/opt/switchback/patch-reviews:ro
```

For each delivery, retain the host's frozen `delivery.patch`, `review.json`
and `manifest.json` in one private directory. Capture `task`, `task_revision`,
`worker_run`, `artifact`, `base` (`git-<commit>`), `patch_sha256` (`sha256:<hex>`)
and `state` (`delivered`) from that delivery. Add `post_apply_sha256` from
independent replay on the pinned repository. The `switchback.repository-replay.v1`
manifest's `source_sha256` covers the clean tree. The two source digests serve
different purposes. Use bare lowercase hex for both.

Obtain the approved policy digest and exact CLI result digest independently
from the reviewer handoff. The operator authenticates the handoff and approves
the finding text for display. Digests check integrity, not reviewer identity.
Keep the original single-line `argus.patch_review_result.v1alpha1` Go CLI
output including its final LF. Stage the first review before the re-review.

```sh
python3 scripts/stage-patch-review --delivery "$FROZEN_DELIVERY" \
  --result "$ARGUS_RESULT" --result-sha256 "$APPROVED_RESULT_SHA256" \
  --policy-sha256 "$APPROVED_POLICY_SHA256" --directory "$PATCH_REVIEW_DIRECTORY"
```

Staging atomically creates a private file named for the artifact. Repeating
identical input succeeds. Conflicting content never replaces a staged file.

The Backend checks the CLI encoding, policy, request and review ID on each
read. It verifies the authenticated tenant, initiator, Workspace, delivered
revision, WorkerRun, artifact, base and checkpoint against PostgreSQL. A
targeted rework must link the previous run, patch, digest and review ID with
the same profile, policy and dimensions. This version supports initial
repository deliveries and subsequent targeted patch rework. Untargeted
continuations and report-targeted rework do not provide this patch lineage.

Use the refresh icon after staging. The Backend reads
`GET /api/v1/tasks/{task_id}/artifacts/{artifact_id}/patch-review` through
the existing actor-scoped gateway. Missing or inaccessible evidence returns
404. An invalid staged observation returns a generic error without exposing
the private input. The public fields include assessment, coverage, findings,
delivery revision and digests. `partial` always means `inconclusive`, even with
zero confirmed findings. `no_findings` only describes the covered scope.
Removing the Backend configuration disables this reader without changing
Task history or the original Argus evidence.

Use this setup on the single-user deployment, including single-user
subscription mode. The separate multi-user HTTPS route allowlist does
not expose the patch review endpoint. Do not bypass that ingress.

## Verify Worker timeline capture with a restricted PostgreSQL role

The execution Backend checks its effective PostgreSQL access before starting
a Worker. Each Display checkpoint updates projections and prunes both replay
windows. Even an empty window requires DELETE on `projection_deltas` and
`projection_command_receipts`. Task projection also reads `intent_id` and
`conversation_id` on `assistant_creation_intent_bindings`. Resolve any
`Worker projection access missing` error on the execution role before
dispatch. These are incremental checks, not a complete role definition.

Patch review and targeted rework additionally use `FOR SHARE` on
`artifact_refs`, which requires UPDATE privilege on at least one column.
In a disposable test database, granting column-level UPDATE on `visible_at`
satisfies that lock without granting updates to the object key or checksum.

After reloading the production Worker page, expand **对话与过程** and
**执行详情** in each round. Confirm that the Run matches the delivery, the
checkpoint is complete, and the command result and frozen links are present.
For Codex ACP, a successful prompt may precede its final command result.
The adapter waits up to 500 ms for already open command IDs and accepts only
matching completed or failed results during that interval. Missing results
are never inferred from the prompt outcome. These changes protect new turns.
They do not reconstruct old `non_backfillable` turns from raw traces.

## Run automatic static patch reviews

This opt-in path uses the same read endpoint as staged observations. It never
changes the Task or submits Accept or Rework. A human initiator decides whether
to accept a delivery, including one with no findings.

1. Apply migration `000032` and back up the Backend data root with PostgreSQL.
2. Prepare `SWITCHBACK_REPOSITORY_SNAPSHOT` with `scripts/repository_workspace.py`.
   Mount the clean snapshot and a trusted local Git repository containing the
   same commit read-only. Keep the writable data root outside the snapshot.
3. Approve an Argus build with `patch-review` and the `patch-static.v1` policy.
   A build with only `report-review` is insufficient. Mount the binary and the
   following JSON file read-only. Replace both placeholders with independently
   approved lowercase SHA-256 values. Use absolute paths inside the Backend.

```json
{
  "executable": "/opt/reviewer/argus",
  "executable_sha256": "<approved binary digest>",
  "repository": "/opt/reviewer/base.git",
  "policy_sha256": "<approved static policy digest>",
  "allowed_paths": ["src/names.py", "tests/test_names.py"]
}
```

4. On the single-user Backend, set `SWITCHBACK_ARGUS_PATCH_REVIEW_CONFIG`
   to the JSON file's absolute path. Leave `SWITCHBACK_ARGUS_PATCH_REVIEW_DIR`
   unset. Restart the Backend. The static reviewer needs local Git, including
   `/usr/bin/git`, and no model credentials.

The reconciler picks up current manual deliveries with a matching
`TaskStageDelivered.v1`, baseline and exactly one frozen patch. It verifies the
bytes, replays the patch on a private copy, checks exact paths and computes the
post-apply digest without executing project code. For a follow-up, target the
reviewed patch in Rework and deliver a complete patch against the same base.
An unbound predecessor or a missing prior receipt cannot start a new chain.

Inspect `argus_patch_review_jobs` by Task and delivery revision. A running
lease expires after 65 seconds. A restart reuses the same request and durable
Argus result. Preserve `$SWITCHBACK_DATA_ROOT/argus-patch-review/`, including
the store identity. A different binary, policy, scope or replacement store
cannot take over existing jobs. Restore the original inputs to resume them.
Transient failures back off and stop on the fifth failed attempt. Integrity
failures stop immediately. Stale deliveries become `superseded`.

With automatic patch review enabled, open **Diff** and leave the workbench
open. The patch-review endpoint returns HTTP 404 with `target_unavailable`
and an optional `review_status` bound to the selected patch, run and digest.
An eligible delivery can show `queued` before the reconciler inserts its job.
While the status is `queued`, `running` or `retrying`, the workbench checks
again every three seconds. A 404 without progress, `failed` or `superseded`
stops polling. A network error or HTTP 5xx gets up to three retries after
3, 6 and 12 seconds. Switching patches cancels the previous check.

Only a verified, committed receipt returns HTTP 200 and ends polling.
Prior reviewed revisions remain readable. Review findings inform the
initiator's decision. Even `no_findings` leaves acceptance manual.

Before rolling back, unset the flag, restart and archive the table and store.
The down migration drops the jobs and receipts.

### Reproduce a crash and targeted Rework offline

Run as a non-root user with Go and cached modules, Python 3, Git and PostgreSQL
17 tools (`initdb`, `pg_ctl`) on PATH. Supply approved values for this host.

```sh
python3 -I -B test/acceptance/repositorycoding/patch_review.py \
  --argus "$ARGUS" --executable-sha256 "$ARGUS_SHA256" \
  --policy-sha256 "$PATCH_STATIC_POLICY_SHA256"
```

The script creates a local Git fixture and a private Unix-socket database,
builds the Backend, and submits two frozen deliveries through the delivery
service. It kills the Backend after Argus persists its first result, verifies
recovery after lease expiry, repeats one targeted HTTP Rework with the same
key, rejects the late receipt, and reads both reviews. It leaves the Task
at manual `delivered` before disposing of the fixture. No Worker or model
provider is needed.
