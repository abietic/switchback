# YHC ACP compatibility smoke

The smoke runs a pinned `yhc serve acp` subprocess through Switchback's ACP
client. A temporary home and WorkingCopy isolate agent state. A local HTTP
fixture supplies synthetic OpenAI Responses. The launcher passes a freshly
generated fixture credential through the child environment, and the fixture
checks that credential on every request.

## Run

Use a trusted YHC checkout containing the ACP `--disable-long-session-services`
flag. Build for the host running the smoke using the toolchain pinned by YHC.

```sh
run_dir=$(mktemp -d)
yhc_source=/absolute/path/to/yhc
(cd "$yhc_source" && GOENV=off GOTOOLCHAIN=go1.27.0 CGO_ENABLED=0 \
  go build -trimpath -buildvcs=false -o "$run_dir/yhc" ./cmd/yhc)
"$run_dir/yhc" serve acp --help | grep -- --disable-long-session-services
shasum -a 256 "$run_dir/yhc"
```

From the Switchback checkout, set the trusted binary's absolute path and the
SHA-256 produced by the build. The smoke checks the digest before launching it.

```sh
SWITCHBACK_TEST_YHC_BINARY="$run_dir/yhc" \
SWITCHBACK_TEST_YHC_SHA256='<sha256 from the build>' \
go test -tags=yhc_acp_smoke -v -count=3 ./test/acceptance/yhcacp -run '^TestYHCACPReportAndRework$'
```

To enforce loopback-only networking on macOS, compile the test before entering
the sandbox. The same environment variables are required for the test process.

```sh
go test -tags=yhc_acp_smoke -c -o "$run_dir/yhc-acp.test" ./test/acceptance/yhcacp
SWITCHBACK_TEST_YHC_BINARY="$run_dir/yhc" \
SWITCHBACK_TEST_YHC_SHA256='<sha256 from the build>' \
/usr/bin/sandbox-exec -p '(version 1) (allow default) (deny network*)
  (allow network-bind (local ip "localhost:*"))
  (allow network-inbound (local ip "localhost:*"))
  (allow network-outbound (remote ip "localhost:*"))' \
  "$run_dir/yhc-acp.test" -test.v -test.count=3 -test.run '^TestYHCACPReportAndRework$'
```

## Acceptance boundary

The smoke checks ACP v1 negotiation, initial report, rework in the same
resident session, and exact session resume in a fresh subprocess. Both follow-up
requests must carry the previous report verbatim in assistant history. Each
prompt must yield the expected report text and a single `end_turn`. The raw
ACP trace must omit the credential and contain one `session/resume` request.

The managed run applies the flag to both subprocesses and requires three
successful foreground requests and zero background requests. It then checks
that a synthetic provider `409` emits one `acp_prompt_failed` update. The ACP
adapter uses the YHC error notification for the active session to reject an
otherwise successful `end_turn`. The default run requires
three foreground requests and at least one background memory extraction as a
positive control. The fixture counts these requests separately and rejects
unrelated calls. Both runs use disabled tools and `YHC_SIMPLE=1`.

The ACP smoke exercises a synthetic Responses endpoint. The next section covers production Worker wiring and Task acceptance.

## Isolated Worker, Argus and Accept

### Browser recording

Stage the checkout and the qualified images on the dedicated Lima VM. On the
desktop, use [the locked Web install](../../../docs/contributing/verification.md#生产-web-与浏览器)
and install full Chromium. Recording opens a visible browser and needs a display,
Node.js, jq, SSH, curl and Python 3. Set `LIMA_HOME` if the selected VM's
`ssh.config` lives outside the default `~/.lima`. The host command opens a
loopback-only SSH forward and follows the same guest checks as the API smoke.
The [recorder](record-browser.mjs) only signals runs directly under
`/var/lib/switchback-engine`. Verify that this directory exists on the guest
outside the checkout. The dedicated guest must already allow `sudo -n` for the
runner, its control signals and summary read. Use absolute paths for `limactl`,
the guest runner and the Playwright module. The host preflight checks local
files and tools. It cannot confirm the display or guest privileges.
Run the following from the desktop checkout root.

```sh
playwright_module_path="$PWD/web/node_modules/playwright/index.mjs"
./scripts/run-yhc-report-review-browser "$new_private_output_dir" "$limactl_path" "$vm" \
  "$guest_checkout/scripts/run-yhc-report-review-acceptance" "$playwright_module_path" \
  --engine-id "$engine_id" --output-parent /var/lib/switchback-engine \
  --worker-image "$worker_image" --backend-image "$backend_image" \
  --web-image "$web_image" --postgres-image "$postgres_image" \
  --argus-binary "$guest_argus_binary" --argus-sha256 "$argus_sha256" \
  --yhc-sha256 "$yhc_sha256"
```

The browser performs the only Create, Rework, and Accept writes. It opens
execution details for both turns, targets the current frozen Artifact when
requesting rework, and verifies that the previous version is read-only. It checks
both report previews against the Artifact checksums read by the guest. The guest
reads each delivery from the API and PostgreSQL and verifies exact receipt bindings,
unchanged first Artifact, resident Worker, one model observation per delivery,
duplicate HTTP 409, two fake requests and zero real requests. After Accept, the
browser reopens the Worker from the refreshed Completed list. It verifies both
turns and the exact frozen previews, plus the absence of Task decision controls.
The host joins browser and guest results by Task, final revision and both report
checksums. Keep both JSON receipts and recordings in the private directory.
`Switchback-lets-quant-browser.webm` records the desktop flow at 1440×900.
`Switchback-lets-quant-mobile.webm` records history at 390×844 in a fresh
context that permits only same-origin reads. It reopens the same Task without
inheriting the desktop storage or submitting another command.
Supply `--market-fixture /absolute/guest/path` with the frozen
facts, three evidence CSVs and two fixture reports to use the market review
profile. Use the Argus or YHC version pinned by the corresponding runbook.

### Named-report browser regression

Append `--named-reports` to the browser command above. Stage all migrations
through `000030` or later. With no `--market-fixture`, the guest generates the
synthetic inputs itself. An optional market fixture still supplies the same
plain Markdown inputs and evidence files as the single-report run. The guest
wraps the first model response with report series A and B and uses the second
response as the B revision.

The first Turn must freeze A1 and B1 together. A1 passes and B1 has three
findings. The browser targets B1 and the resident YHC process delivers only B2,
which passes independently. The guest checks the exact stored rework target,
one recorded Argus job per report, and byte-for-byte stability of A1/B1 and
their receipts after rework and Accept. The browser joins its A1, B1 and B2
receipts with the guest summary, verifies that only B has two versions and
refreshes the completed Task at both 1440×900 and 390×844. The relay permits
one local fake request per Turn and rejects duplicates with HTTP 409. Expected
real model requests are zero.

The generated named scenario includes a frozen CSV metric table in each report.
At both viewport sizes the browser checks each cell against rows read from the
input fixture, alongside its own version’s Argus receipt. Market fixture reports
can include a `Frozen review metrics` heading and a tilde-fenced CSV block to
exercise the same assertions.

The host output directory contains the browser proof and both recordings. The
guest evidence directory keeps the original report bytes and Argus results.
Keep these outputs local. The command without `--named-reports` still runs
the single-report scenario.

### API migration report and CSV regression

Append `--api-migration` to the browser command and pin a local Argus build
with `api-migration-checks.v1` support. This scenario generates fixed
`facts.json` and `checks.csv`. The first report omits one approved check
and misstates a second. The same YHC Worker revises the exact frozen report
after Argus review. The browser checks each version's CSV and receipt at both
viewports after Accept. The fake upstream receives two local requests. Omit
both `--named-reports` and `--market-fixture` when selecting this scenario.

### WorkerSession close and replay

Append `--close-session` to the browser command to close the idle Session
after Accept. The browser submits the real close, drops the first successful
response locally, then reloads the same tab and uses the workbench retry button.
The runner requires matching request bytes and response bytes, one recorded
receipt, one close event, one runtime release event, and exactly one slot
release. Both viewports reopen the two frozen reports and their receipts after
closure.

### Recover a YHC report Worker after an interrupted settlement

Append one of the following option sets to the browser command above.
Use migrations through `000031`, the candidate Backend **and** Worker Shim.

- `--api-migration --close-session --recover-worker` runs the API migration fixture.
- `--named-reports --close-session --recover-worker` runs the synthetic A/B
  fixture with no `--market-fixture`. The recovered first Turn freezes A1 and B1.
  Target B1 for Rework, verify B2 passes, and confirm A1, B1 and their original
  receipts remain unchanged through Accept, close replay and both history views.

Run this destructive fault only in the dedicated offline fixture. The runner
creates its own PostgreSQL database, internal network and loopback fake
Responses upstream.

1. Submit a new Task from the workbench. A fixture trigger raises SQLSTATE
   `42501` during interrupt acknowledgement. A nontransactional sequence
   proves that the statement ran even though the transaction rolled back.
2. Once the first terminal event is durable at `accepted`, SIGKILL the
   Backend and then its Worker. Check that the first permit is consumed,
   the Task still has revision 3 and there is no published report.
3. Remove the fixture trigger and restart only the Backend. Require a single
   completed settlement, a fenced generation 1, a healthy generation 2 with
   a rotated credential, one held reservation and one fake request. The
   replacement must open the recorded AgentSession. It cannot send a prompt
   to reconstruct history.
4. Verify the initial Argus receipts, then allow one new fixture request for
   targeted Rework. Require the previous assistant response in the ACP
   history, distinct frozen versions and the same AgentSession. Complete
   Accept, close replay and history checks at both viewport sizes.

The runner opts into `SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED=1` together
with `SWITCHBACK_YHC_AGENT_PROFILE_ENABLED=1`. In this relay configuration,
only the YHC first-report profile is available. YHC coding is excluded.
The default stays off. An active or unproven Turn cannot be retried by
this path. Releasing a continuity slot does not retire the first-report
Engine reservation. The disposable database is removed during teardown.

### API smoke

The full acceptance runs a fresh Task through the normal production Backend,
Worker Shim and Web API. Its synthetic reports and NAV evidence are generated
locally. Use an idle, dedicated Linux/ARM64 Docker Engine with classic
overlay2 backed by XFS project quotas and at least 10 GiB of writable-layer
capacity. Install `xfs_io`, `xfs_quota` and Python 3.11 or later on that host.

Build the ordinary Switchback Backend, Worker and production Web images
from the Switchback revision under test. Use an existing local PostgreSQL image.
The verified YHC Linux/ARM64 build comes from public commit
[`e3f201bf77a2d4862cf170b0f752d237c202c34e`](https://github.com/abietic/yhc/commit/e3f201bf77a2d4862cf170b0f752d237c202c34e).
Use a clean checkout at that commit and verify the binary digest before staging
the Worker image.

```sh
yhc_source=/absolute/path/to/yhc
yhc_binary=/absolute/path/to/yhc-linux-arm64
yhc_commit=e3f201bf77a2d4862cf170b0f752d237c202c34e
yhc_sha256=9f36d8c3348ade5e14c71a063b884020ec01ce7a3ba94b943086e4c887f1d0d0
(
  set -eu
  cd "$yhc_source"
  test "$(git rev-parse HEAD)" = "$yhc_commit"
  GOENV=off GOTOOLCHAIN=go1.27.0 GOOS=linux GOARCH=arm64 GOARM64=v8.0 CGO_ENABLED=0 \
    go build -trimpath -buildvcs=false -o "$yhc_binary" ./cmd/yhc
  printf '%s  %s\n' "$yhc_sha256" "$yhc_binary" | sha256sum -c -
)
```

Build Linux/ARM64 Argus from the verified
[`fad5df26c17d656dad20923c92ff57e5f14951fc`](https://github.com/abietic/argus/commit/fad5df26c17d656dad20923c92ff57e5f14951fc)
revision containing `report-review`. Keep the source revisions and binary
SHA-256 values with the run evidence.

Build an optional derivative of the Worker image using an existing local
base image and the verified YHC binary. The derivative uses a separate
LiteLLM alias for the Responses route.

```sh
# Run from the Switchback checkout on the qualified Docker host.
context=$(mktemp -d)
install -m 0555 "$yhc_binary" "$context/yhc"
install -m 0644 images/worker/litellm/yhc-config.yaml "$context/yhc-config.yaml"
docker build --pull=false --network=none -f images/worker/Dockerfile.yhc \
  --build-arg WORKER_BASE="$worker_base_image" --build-arg YHC_SHA256="$yhc_sha256" \
  -t switchback-worker-yhc:offline "$context"
```

If the Engine requires a named base for `FROM`, use a local tag for the verified
base image and keep its image ID or digest with the evidence.

```sh
sudo ./scripts/run-yhc-report-review-acceptance \
  --engine-id "$engine_id" --output-parent "$private_output_parent" \
  --worker-image switchback-worker-yhc:offline --backend-image "$backend_image" \
  --web-image "$web_image" --postgres-image "$postgres_image" \
  --argus-binary "$argus_binary" --argus-sha256 "$argus_sha256" \
  --yhc-sha256 "$yhc_sha256"
```

The runner enables `SWITCHBACK_YHC_AGENT_PROFILE_ENABLED=1` on the isolated
Backend and selects `deepseek-yhc-first-report-v1` through the direct Task API.
The profile requires the existing first-report relay, the qualified Engine and
Worker delivery with Assistant disabled. The default smoke keeps Runtime
replacement disabled. It uses
the same capacity admission and 10 GiB hard limit as the Codex first-report
profile. YHC's launcher and local proxy endpoint are fixed by the server.
The mounted private `.yhc` directory keeps transcripts out of frozen
WorkingCopy results. The default deployment continues to select Codex.

The test checks the actual Worker binary, XFS limit and internal-only network.
Both turns run under the same resident YHC process and ACP session. It verifies
the two frozen reports, their Trace digests and one applied model observation
per turn. The first Argus receipt has three findings, and all three appear in
the Rework prompt. The revised report has a passing receipt and the first
Artifact retains its original bytes. The fixed actor uses the production Web
same-origin API to Accept the current delivery and reads the completed
projection again.

Only the loopback fake Responses upstream receives requests. Each delivery
consumes the relay's permit once, and a duplicate to the relay returns HTTP
`409` before reaching the fake upstream. The runner resets the fixture permit
between deliveries and checks for exactly two fake requests. It cleans up its
own containers, network and volumes and writes `summary.json` in the private
evidence directory after cleanup. Keep that directory local.
