# Argus delivery review feedback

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

`GET /api/v1/tasks/{task_id}/delivery-review` returns the current Task revision and its current report's review, or `review: null`. In the production Worker page, select **Check Argus review** under **Delivery review**. A rework replaces the current report's review view as the Task moves to a new delivery. The separate **Accept** and **Request rework** actions remain available through the Task initiator's command path.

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

In the Worker workbench, choose **Report series**, then **Delivery version**.
**Compare with** lists versions of that series in the same Task. Each panel
loads its own frozen receipt through
`GET /api/v1/tasks/{task_id}/artifacts/{artifact_id}/delivery-review`.
The response is the existing receipt when recorded. Until then it returns
`404 target_unavailable` and includes `review_status` only if the authorized
frozen report has a matching job. The status gives the exact Artifact ID,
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
manual deliveries in that Workspace. Each job binds its revision, WorkerRun,
complete report and approved profile digest before launching the reviewer. The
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
