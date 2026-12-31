import { expect, test, type Locator, type Page } from "@playwright/test";
import type { ProjectionDelta, WorkerDetailData } from "../src/api/contracts";
import { demoArtifacts } from "../src/demo/data";
import { installFrontierEventHarness, mockFrontier, productionWorkerSnapshot } from "./frontierMock";

test("reviews a Worker patch from the Task index", async ({ page }) => {
  await mockFrontier(page);
  await page.goto("/tasks");
  const openWorker = page.getByRole("button", {
    name: "Open Worker session-local-01 for Repair counter boundary behavior",
  });
  await openWorker.focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/workers\/session-local-01$/);
  await expect(page.getByLabel("Execution status")).toContainText("TaskDelivered");
  await page.getByRole("button", { name: "Diff" }).click();
  await expect(page.getByLabel("Changed files")).toBeVisible();
  await expect(page.getByRole("treeitem", { name: /counter\.go/ })).toBeVisible();
  await expect(page.getByText("1 files")).toBeVisible();
});

async function openRecoveryFromTask(page: Page, phase: "exhausted" | "recovered") {
  await mockFrontier(page);
  await installFrontierEventHarness(page);
  const session = "session-local-01";
  const snapshot = productionWorkerSnapshot(session);
  const recovered = phase === "recovered";
  await page.route(`**/api/v1/views/worker_detail/${session}`, (route) => route.fulfill({
    json: {
      ...snapshot,
      available_actions: [],
      data: {
        ...snapshot.data,
        status: "waiting_user", status_tone: "waiting", task_status: "waiting_user",
        task_status_label: "Waiting User", run_status: "waiting_user", turn_status: "failed",
        runtime_generation: recovered ? 2 : 1,
        runtime_recovery: {
          status: recovered ? "runtime_recovered" : "runtime_recovery_failed",
          phase, failed_generation: 1, replacement_generation: recovered ? 2 : null,
          attempt_count: recovered ? 1 : 0, continuity_status: "unproven",
          evidence_at: "2026-07-26T09:00:00Z",
          outcome_reason: recovered ? "recovery_continuity_unproven" : "runtime_fencing_failed",
        },
        waiting_user: {
          reason: recovered ? "worker_waiting_user" : "runtime_recovery_failed",
          message: recovered
            ? "Worker needs input before it can continue."
            : "Runtime recovery stopped after its single safe replacement attempt.",
          allowed_actions: ["reply", "cancel"],
        },
      },
    },
  }));

  await page.goto("/tasks");
  await page.getByLabel("Task filter").getByText("全部", { exact: true }).click();
  await page.getByRole("searchbox", { name: "搜索任务" }).fill("task-switchback-counter");
  await page.getByRole("row").filter({ hasText: "task-switchback-counter" }).getByRole("button").click();
  await page.getByText("运行诊断", { exact: true }).click();
  const metadata = page.locator("details[open] .metadata-list");
  await expect(metadata.getByText(session, { exact: true })).toBeVisible();
  await expect(metadata.getByText(snapshot.data.active_worker_run_id ?? "None", { exact: true })).toBeVisible();
  await page.getByText("运行诊断", { exact: true }).click();
  return page.getByLabel("Runtime recovery");
}

test("checks an exhausted recovery from a Task ID without assuming a replacement", async ({ page }) => {
  const recovery = await openRecoveryFromTask(page, "exhausted");
  await expect(recovery).toContainText("Attempt 0/1");
  await expect(recovery).toContainText("Continuity Unproven");
  await expect(recovery).toContainText("Failed Runtime fencing could not be proven");
  await expect(page.getByText(/Check whether earlier actions took effect before continuing/)).toBeVisible();
  await expect(page.getByText(/after its single safe replacement attempt/)).toHaveCount(0);
});

test("distinguishes a recovered Runtime from an interrupted turn with an unknown result", async ({ page }) => {
  const recovery = await openRecoveryFromTask(page, "recovered");
  await expect(recovery).toBeVisible();
  await expect(recovery).toContainText("Runtime Recovered");
  await expect(recovery).toContainText("Generation 1 → 2");
  await expect(recovery).toContainText("Attempt 1/1");
  await expect(recovery).toContainText("Continuity Unproven");
  await expect(recovery).toContainText("Turn result unknown");
  await expect(recovery).toContainText("Check the interrupted turn");
  await expect(page.getByText("Worker needs input before it can continue.")).toBeVisible();
});

test("finds recovery evidence again after checking the waiting message on a narrow screen", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const recovery = await openRecoveryFromTask(page, "recovered");
  const views = page.getByRole("navigation", { name: "Worker views" });
  await views.getByRole("button", { name: "对话与过程" }).click();
  await expect(page.getByText("Worker needs input before it can continue.")).toBeVisible();
  await expect(recovery).toBeHidden();
  await views.getByRole("button", { name: "交付产物" }).click();
  await expect(recovery).toBeVisible();
  await expect(recovery).toContainText("Turn result unknown");
});

test("fails closed when Artifact detail authority does not match the requested Artifact", async ({ page }) => {
  await mockFrontier(page);
  await page.route("**/api/v1/views/artifact_detail/artifact-patch-01", async (route) => {
    return route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        schema_version: "frontier.projection_snapshot.v1",
        view_type: "artifact_detail",
        view_id: "artifact-other",
        tenant_id: "tenant-local",
        view_epoch: 1,
        view_cursor: 1,
        projection_version: 1,
        query_fingerprint: "artifact-invalid",
        generated_at: "2026-07-23T09:37:00Z",
        data: demoArtifacts["artifact-patch-01"],
        available_actions: [{
          action: "artifact.download",
          target_id: "artifact-patch-01",
          expected_revision: 1,
        }],
        related_refs: [],
      }),
    });
  });
  await page.goto("/workers/session-local-01");
  await page.getByRole("button", { name: "Diff" }).click();

  await expect(page.getByRole("alert")).toContainText("Artifact unavailable");
  await expect(page.getByLabel("Changed files")).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Download artifact" })).toHaveCount(0);
});

test("keeps Worker execution bounded beside the Workbench in focused shell mode", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  await mockFrontier(page);
  await page.goto("/workers/session-local-01");

  await expect(page.getByTestId("product-shell")).toHaveAttribute("data-shell-mode", "focused");
  await expect(page.getByText("Deliverables", { exact: true })).toBeVisible();
  await expect(page.getByText("Web IDE", { exact: true })).toHaveCount(0);
  const execution = page.locator("[data-region='worker-execution']");
  await expect(execution).toBeVisible();
  const bounds = await execution.evaluate((element) => {
    const style = getComputedStyle(element);
    const rect = element.getBoundingClientRect();
    return {
      overflowY: style.overflowY,
      top: rect.top,
      bottom: rect.bottom,
      viewport: window.innerHeight,
      documentOverflow: document.documentElement.scrollWidth > document.documentElement.clientWidth,
    };
  });
  expect(bounds.overflowY).toBe("auto");
  expect(bounds.top).toBeGreaterThanOrEqual(52);
  expect(bounds.bottom).toBeLessThanOrEqual(bounds.viewport);
  expect(bounds.documentOverflow).toBe(false);
});

test("reviews a long Artifact patch in one bounded mobile viewport without reverse Worker authority", async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 720 });
  await mockFrontier(page);
  const artifact = demoArtifacts["artifact-patch-01"];
  await page.route("**/api/v1/views/artifact_detail/artifact-patch-01", async (route) => {
    return route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        schema_version: "frontier.projection_snapshot.v1",
        view_type: "artifact_detail",
        view_id: artifact.artifact_id,
        tenant_id: "tenant-local",
        view_epoch: 1,
        view_cursor: 1,
        projection_version: 1,
        query_fingerprint: "artifact-mobile-patch",
        generated_at: "2026-07-29T00:00:00Z",
        data: {
          ...artifact,
          checksum: `sha256:${"a".repeat(64)}`,
          runtime_generation: 4,
          content: `${artifact.content}+const mobileOverflowEvidence = "${"x".repeat(320)}";\n`,
        },
        available_actions: [{
          action: "artifact.download",
          target_id: artifact.artifact_id,
          expected_revision: 1,
        }],
        related_refs: [],
      }),
    });
  });
  await page.goto("/artifacts/artifact-patch-01");

  await expect(page.getByTestId("product-shell")).toHaveAttribute("data-shell-mode", "focused");
  await expect(page.getByText("Review only · not applied")).toBeVisible();
  await expect(page.getByLabel("Artifact provenance")).toContainText("Generation4");
  const viewport = page.getByTestId("artifact-content-viewport");
  const bounds = await viewport.evaluate((element) => {
    const style = getComputedStyle(element);
    return {
      overflowX: style.overflowX,
      clientWidth: element.clientWidth,
      scrollWidth: element.scrollWidth,
      documentOverflow: document.documentElement.scrollWidth > document.documentElement.clientWidth,
    };
  });
  expect(bounds.overflowX).toBe("auto");
  expect(bounds.scrollWidth).toBeGreaterThan(bounds.clientWidth);
  expect(bounds.documentOverflow).toBe(false);

  await expect(page.getByRole("button", { name: /Return to Worker/ })).toHaveCount(0);
});

test("blocks checksum-failed Artifact content actions in the real focused route", async ({ page }) => {
  await mockFrontier(page);
  await page.goto("/artifacts/artifact-checksum-failed");

  await expect(page.getByRole("alert")).toContainText("Checksum verification failed");
  await expect(page.getByRole("link", { name: "Download artifact" })).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "Result" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: /Return to Worker/ })).toHaveCount(0);
});

test("continues a delivered Task with the exact execution tuple", async ({ page }) => {
  await mockFrontier(page);
  await installFrontierEventHarness(page);
  const requests: Array<Record<string, unknown>> = [];
  await page.route("**/api/v1/tasks/task-switchback-counter/continue", async (route) => {
    requests.push(route.request().postDataJSON());
    return route.fulfill({
      status: 202,
      contentType: "application/json",
      body: JSON.stringify({ command_id: "command-task-chat", status: "accepted" }),
    });
  });
  await page.goto("/workers/session-local-01");
  await page.getByRole("textbox", { name: "Continue with this worker" }).fill("Explain the verification result");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Command accepted" })).toBeVisible();
  expect(requests).toHaveLength(1);
  expect(requests[0]).toMatchObject({
    schema_version: "gateway.task_continuation.v1",
    expected_task_revision: 8,
    worker_session_id: "session-local-01",
    expected_session_revision: 14,
    worker_run_id: "run-03",
    expected_run_revision: 7,
    agent_turn_id: "turn-05",
    expected_turn_revision: 3,
    interaction_kind: "chat",
    message: "Explain the verification result",
  });
});

function watchDetailReads(page: Page, session: string) {
  const reads: string[] = [];
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (request.method() === "GET" && url.pathname === `/api/v1/views/worker_detail/${session}`) {
      reads.push(request.url());
    }
  });
  return reads;
}

test("accepts a delivered Task with exact projected revision authority", async ({ page }) => {
  await verifyTaskAcceptance(page, "delta");
});

async function verifyTaskAcceptance(page: Page, delivery: "delta" | "lost-final" | "silent" | "lost-response") {
  if (delivery === "silent") await page.clock.install();
  await mockFrontier(page);
  const events = await installFrontierEventHarness(page);
  const snapshot = productionWorkerSnapshot("session-local-01");
  const reads = watchDetailReads(page, snapshot.view_id);
  const requests: Array<Record<string, unknown>> = [];
  await page.route("**/api/v1/tasks/task-switchback-counter/accept", async (route) => {
    requests.push(route.request().postDataJSON());
    await route.fulfill({
      status: 202,
      contentType: "application/json",
      body: delivery === "lost-response"
        ? '{"command_id":'
        : JSON.stringify({ command_id: "command-task-accept", status: "accepted" }),
    });
  });
  await page.goto("/workers/session-local-01");

  const badge = page.locator(".studio-task-header .status-badge");
  await expect.poll(async () => (await events.inspectSources()).at(-1)?.readyState).toBe(1);
  const initial = await events.inspectSources();
  const readCount = reads.length;
  const accept = page.getByRole("button", { name: "Accept" });
  if (delivery !== "delta") await accept.tap();
  else await accept.click();
  const retry = page.getByRole("button", { name: "Retry Task decision" });
  if (delivery === "lost-response") await expect(retry).toBeEnabled();
  else await expect(page.getByRole("status").filter({ hasText: "Acceptance submitted." })).toBeVisible();
  await expect(badge).toHaveText("Delivered");
  await expect(accept).toBeDisabled();
  // On mobile the composer stays mounted in the hidden conversation pane.
  const pending = page.locator(".studio-composer .pending-count");
  await expect(pending).toHaveText("1 pending");
  expect(reads).toHaveLength(readCount);
  const revision = snapshot.data.session_revision + 1;
  const delta = workerDelta(snapshot, {
    task_status: "completed", task_status_label: "Accepted", task_revision: 9, session_revision: revision,
  }, [{ action: "worker.follow_up", target_id: snapshot.view_id, expected_revision: revision }]);
  const receipt = {
    command_id: "command-task-accept",
    client_command_id: requests[0].idempotency_key,
  };
  if (delivery === "delta") {
    await events.emitLatest("projection_delta", { ...delta, ...receipt });
  } else {
    // Hold the authoritative receipt so the badge and pending state can be checked separately.
    const detail = `/api/v1/views/worker_detail/${snapshot.view_id}`;
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    await page.route((url) => url.pathname === detail, async (route) => {
      await held;
      await route.fulfill({ json: {
        ...snapshot, ...delta.payload, view_cursor: delta.view_cursor,
        projection_version: delta.result_projection_version, command_receipts: [receipt],
      } });
    }, { times: 1 });
    try {
      if (delivery === "lost-response") {
        await events.emitLatest("projection_delta", { ...delta, ...receipt });
      } else if (delivery === "silent") {
        await page.clock.fastForward(45_000);
      } else {
        await events.emitLatest("projection_heartbeat", {
          schema_version: "frontier.projection_heartbeat.v1",
          view_type: snapshot.view_type, view_id: snapshot.view_id,
          view_epoch: snapshot.view_epoch, view_cursor: delta.view_cursor,
        });
      }
      await expect.poll(() => reads.length).toBe(readCount + 1);
      expect(new URL(reads.at(-1)!).searchParams.getAll("reconcile_client_command_id")).toEqual([receipt.client_command_id]);
      if (delivery === "lost-response") {
        await expect(badge).toHaveText("Accepted");
        await expect(accept).toHaveCount(0);
      } else {
        await expect(badge).toHaveText("Delivered");
        await expect(accept).toBeDisabled();
      }
      await expect(pending).toHaveText("1 pending");
    } finally {
      release();
    }
    await expect.poll(async () => (await events.inspectSources()).slice(initial.length - 1)
      .map((source) => source.readyState)).toEqual([2, 1]);
    const resumed = new URL((await events.inspectSources()).at(-1)!.url, page.url());
    expect(resumed.pathname).toBe(detail + "/events");
    expect(resumed.searchParams.get("cursor")).toBe(`${snapshot.view_epoch}:${delta.view_cursor}`);
  }
  // Collapsed diagnostics also contain the word "Accepted".
  await expect(badge).toHaveText("Accepted");
  await expect(badge).toBeVisible();
  await expect(pending).toHaveCount(0);
  await expect(retry).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Accept" })).toHaveCount(0);
  await expect(page.getByText("交付已验收 · 归档只读", { exact: true })).toBeVisible();
  expect(reads).toHaveLength(readCount + (delivery === "delta" ? 0 : 1));
  if (delivery === "delta") expect(await events.inspectSources()).toEqual(initial);
  expect(requests).toHaveLength(1);
  expect(requests[0]).toMatchObject({
    schema_version: "gateway.task_command.v1",
    expected_task_revision: 8,
  });
  expect(requests[0].idempotency_key).toMatch(/^web-task-/);
  expect(requests[0]).not.toHaveProperty("message");
}

test("requests Task rework with exact revision and explicit feedback", async ({ page }) => {
  await mockFrontier(page);
  await installFrontierEventHarness(page);
  const requests: Array<Record<string, unknown>> = [];
  await page.route("**/api/v1/tasks/task-switchback-counter/rework", async (route) => {
    requests.push(route.request().postDataJSON());
    await route.fulfill({
      status: 202,
      contentType: "application/json",
      body: JSON.stringify({ command_id: "command-task-rework", status: "accepted" }),
    });
  });
  await page.goto("/workers/session-local-01");

  await page.getByRole("textbox", { name: "Request changes message" }).fill("Add the missing negative-boundary proof.");
  await page.getByRole("button", { name: "Request changes" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Rework submitted." })).toBeVisible();
  expect(requests).toHaveLength(1);
  expect(requests[0]).toMatchObject({
    schema_version: "gateway.task_command.v1",
    expected_task_revision: 8,
    message: "Add the missing negative-boundary proof.",
  });
  expect(requests[0].idempotency_key).toMatch(/^web-task-/);
});

test("preserves a stale Task draft and requires an explicit resend", async ({ page }) => {
  await mockFrontier(page);
  await installFrontierEventHarness(page);
  const requests: Array<Record<string, unknown>> = [];
  await page.route("**/api/v1/tasks/task-switchback-counter/continue", async (route) => {
    requests.push(route.request().postDataJSON());
    if (requests.length === 1) {
      return route.fulfill({
        status: 409,
        contentType: "application/json",
        body: JSON.stringify({ code: "stale_target", view_ref: "/api/v1/views/worker_detail/session-local-01" }),
      });
    }
    return route.fulfill({
      status: 202,
      contentType: "application/json",
      body: JSON.stringify({ command_id: "command-task-resend", status: "accepted" }),
    });
  });
  await page.goto("/workers/session-local-01");
  const composer = page.getByRole("textbox", { name: "Continue with this worker" });
  await composer.fill("Keep this draft through refresh");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(page.getByRole("alert")).toContainText("review your draft and send it again");
  await expect(composer).toHaveValue("Keep this draft through refresh");
  await expect(page.getByRole("button", { name: "Retry" })).toHaveCount(0);
  await page.getByRole("button", { name: "Send" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Command accepted" })).toBeVisible();
  expect(requests).toHaveLength(2);
  expect(requests[1].idempotency_key).not.toBe(requests[0].idempotency_key);
});

test("closes an eligible Session even when its detail retains the completed Task and Run IDs", async ({ page }) => {
  await verifySessionClose(page, "desktop");
});

test.describe("mobile Worker session", () => {
  test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  test("reconciles a lost acceptance on heartbeat without resubmitting", async ({ page }) => {
    await verifyTaskAcceptance(page, "lost-final");
  });
  test("reconciles acceptance on a silent open stream without resubmitting", async ({ page }) => {
    await verifyTaskAcceptance(page, "silent");
  });
  test("checks the receipt for a projected acceptance after a truncated 202 without resubmitting", async ({ page }) => {
    await verifyTaskAcceptance(page, "lost-response");
  });
  test("can reopen a Worker without scrolling the task table sideways beside the capacity panel", async ({ page }) => {
    await page.setViewportSize({ width: 915, height: 412 });
    await mockFrontier(page);
    await installFrontierEventHarness(page);
    await page.goto("/workers/session-local-01");
    await page.getByRole("link", { name: "返回任务列表" }).tap();
    const open = page.getByRole("button", { name: /Open Worker session-local-01 for/ });
    // Playwright's tap would scroll a clipped button into view.
    await expect(open).toBeInViewport({ ratio: 1 });
    await open.tap();
    await expect(page).toHaveURL(/\/workers\/session-local-01$/);
    await expect(page.getByRole("heading", { name: "Repair counter boundary behavior" })).toBeVisible();
  });
  async function returnToUnavailableWorker(page: Page) {
    await page.goto("/workers/session-local-01");
    const accept = page.getByRole("button", { name: "Accept", exact: true });
    await expect(accept).toBeVisible();
    await page.getByRole("button", { name: "任务与轮次" }).tap();
    await page.getByRole("link", { name: "返回任务列表" }).tap();
    const detail = "**/api/v1/views/worker_detail/session-local-01";
    await page.route(detail, (route) => route.fulfill({ status: 503, json: {} }));
    const reopen = page.getByRole("button", { name: /Open Worker session-local-01 for/ });
    await expect(reopen).toBeInViewport({ ratio: 1 });
    await reopen.tap();
    const retry = page.getByRole("button", { name: "Retry Worker detail" });
    await expect(retry).toBeInViewport();
    return { accept, detail, retry };
  }
  test("keeps the Diff and review actions reachable after a failed return in landscape", async ({ page }) => {
    await page.setViewportSize({ width: 740, height: 360 });
    await mockFrontier(page);
    await installFrontierEventHarness(page);
    const submissions: string[] = [];
    await page.route("**/api/v1/tasks/task-switchback-counter/{accept,rework}", (route) => {
      submissions.push(new URL(route.request().url()).pathname);
      return route.fulfill({ status: 202, json: { command_id: "command-task-accept", status: "accepted" } });
    });
    const { accept, detail, retry } = await returnToUnavailableWorker(page);
    await page.getByRole("button", { name: "Diff", exact: true }).tap();
    const file = page.getByRole("treeitem", { name: /counter\.go/ });
    await file.scrollIntoViewIfNeeded();
    await expect(file).toBeInViewport({ ratio: 1 });
    await file.tap();
    const feedback = page.getByRole("textbox", { name: "Request changes message" });
    const rework = page.getByRole("button", { name: "Request changes", exact: true });
    await feedback.fill("Check the upper bound");
    await accept.scrollIntoViewIfNeeded();
    const actions = [rework, accept];
    const locked: string[] = [];
    for (const action of actions) {
      await expect(action).toBeInViewport({ ratio: 1 });
      await expect(action).toBeDisabled();
      locked.push(await action.evaluate((el) => getComputedStyle(el).backgroundColor));
      await action.tap({ force: true });
    }
    await page.getByRole("button", { name: "Report", exact: true }).tap();
    await expect(page.getByRole("navigation", { name: "报告目录" })).toBeVisible();
    await page.unroute(detail);
    await retry.tap();
    for (const [i, action] of actions.entries()) {
      await expect(action).toBeEnabled();
      await action.tap({ trial: true });
      await expect(action).not.toHaveCSS("background-color", locked[i]);
    }
    await expect(feedback).toHaveValue("Check the upper bound");
    await feedback.fill("  ");
    await expect(rework).toBeDisabled();
    await expect(accept).toBeEnabled();
    expect(submissions).toEqual([]);
    await accept.tap();
    await expect(page.getByText("Acceptance submitted.", { exact: true })).toBeVisible();
    expect(submissions).toEqual(["/api/v1/tasks/task-switchback-counter/accept"]);
  });
  async function mockDiagnostics(page: Page) {
    await page.route("**/api/v1/views/worker_detail/session-local-01/diagnostics**", (route) => route.fulfill({
      json: { links: [], grafana_status: "disabled", langfuse_status: "identity_unavailable" },
    }));
  }

  async function swipeDiagnostics(page: Page, drawer: Locator) {
    const last = drawer.getByText(/Langfuse link unavailable/);
    await expect(last).toBeVisible();
    await expect(drawer.locator(".studio-runtime")).toBeInViewport({ ratio: 1 });
    // A locator action could scroll the page too. Keep every contact inside the drawer.
    const box = await drawer.boundingBox();
    if (!box) throw new Error("Expected an open diagnostics drawer");
    const cdp = await page.context().newCDPSession(page);
    const swipe = async () => {
      for (const fraction of [0.85, 0.68, 0.51, 0.34, 0.17]) {
        await cdp.send("Input.dispatchTouchEvent", {
          type: fraction === 0.85 ? "touchStart" : "touchMove",
          touchPoints: [{ x: box.x + box.width / 2, y: box.y + box.height * fraction }],
        });
      }
      // Hold the finger still before lifting to avoid momentum between swipes.
      await page.waitForTimeout(120);
      await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    };
    try {
      const remaining = () => drawer.evaluate(el => el.scrollHeight - el.clientHeight - el.scrollTop);
      expect(await remaining()).toBeGreaterThan(1);
      for (let i = 0; i < 12 && await remaining() > 1; i++) await swipe();
      expect(await remaining()).toBeLessThanOrEqual(1);
      await expect(last).toBeInViewport({ ratio: 1 });
      await swipe(); // A fresh gesture at the boundary should not push the toggle offscreen.
      expect(await drawer.boundingBox()).toEqual(box);
      await expect(last).toBeInViewport({ ratio: 1 });
      return last;
    } finally {
      await cdp.detach();
    }
  }

  for (const [width, height] of [[480, 240], [520, 320], [568, 320], [640, 280], [896, 561]]) {
    test(`keeps the last diagnostic readable under a retry notice at ${width}x${height}`, async ({ page }) => {
      await mockFrontier(page);
      await installFrontierEventHarness(page);
      await mockDiagnostics(page);
      await returnToUnavailableWorker(page);
      await page.setViewportSize({ width, height });
      const retry = page.getByRole("button", { name: "Retry Worker detail" });
      await expect(retry).toBeInViewport({ ratio: 1 });
      const toggle = page.getByText("运行诊断", { exact: true });
      await toggle.tap();
      const drawer = page.getByRole("region", { name: "运行诊断", exact: true });
      await expect(toggle).toBeInViewport({ ratio: 1 });
      await expect(drawer.getByText(/Healthy · Generation/)).toBeInViewport({ ratio: 1 });
      const last = await swipeDiagnostics(page, drawer);
      await expect(toggle).toBeInViewport({ ratio: 1 });
      await toggle.focus();
      await page.keyboard.press("Tab");
      await expect(drawer).toBeFocused();
      await page.keyboard.press("Home");
      // Runtime is already readable before the Home scroll has reached its endpoint.
      await expect(drawer).toHaveJSProperty("scrollTop", 0);
      await expect(drawer.getByText(/Healthy · Generation/)).toBeInViewport({ ratio: 1 });
      await page.keyboard.press("End");
      await expect(last).toBeInViewport({ ratio: 1 });
      await expect(toggle).toBeInViewport({ ratio: 1 });
      await toggle.tap();
      await expect(drawer).toBeHidden();
      await toggle.tap();
      await expect(drawer).toHaveJSProperty("scrollTop", 0);
      await expect(drawer.locator(".studio-runtime")).toBeInViewport({ ratio: 1 });
    });
  }
  for (const [source, retryRead, landscape] of [
    ["a delta gap", false],
    ["the menu", false], ["the menu", true],
    ["the round rail", false], ["the round rail", true],
    ["the round rail", true, { width: 740, height: 360 }],
    ["the round rail", true, { width: 480, height: 240 }],
  ] as const) {
    const gap = source === "a delta gap";
    const cause = gap ? source : `returning via ${source}${retryRead ? " and retrying" : ""}`;
    const size = landscape ? ` in landscape at ${landscape.width}x${landscape.height}` : "";
    test(`settles a late 202 during a detail read after ${cause}${size}`, async ({ page }) => {
      await mockFrontier(page);
      await mockDiagnostics(page);
      const events = await installFrontierEventHarness(page);
      const session = "session-local-01";
      const reads = watchDetailReads(page, session);
      const snapshot = productionWorkerSnapshot(session);
      const keys: string[] = [];
      let sendReceipt!: () => void;
      const receipt = new Promise<void>((resolve) => { sendReceipt = resolve; });
      await page.route("**/api/v1/tasks/task-switchback-counter/accept", async (route) => {
        keys.push(route.request().postDataJSON().idempotency_key);
        await receipt;
        await route.fulfill({ status: 202, json: { command_id: "cmd-accept", status: "accepted" } });
      });
      await page.goto(`/workers/${session}`);
      const origin = await page.evaluate(() => performance.timeOrigin);
      await page.getByRole("button", { name: "Accept", exact: true }).tap();
      await expect.poll(() => keys.length).toBe(1);
      const revision = snapshot.data.session_revision + 1;
      const accepted = workerDelta(snapshot, {
        task_status: "completed", task_status_label: "Accepted", task_revision: 9, session_revision: revision,
        runtime_health: "Active",
      }, [{ action: "worker.follow_up", target_id: session, expected_revision: revision }]);
      const ids = { client_command_id: keys[0], command_id: "cmd-accept" };
      await events.emitLatest("projection_delta", { ...accepted, ...ids });
      const badge = page.locator(".studio-task-header .status-badge");
      await expect(badge).toHaveText("Accepted");

      // Simulate another page closing. A gap exposes the final delta, a return only the snapshot.
      const terminal = workerDelta({
        ...snapshot, ...accepted.payload, view_cursor: accepted.view_cursor + 1,
        projection_version: accepted.result_projection_version + 1,
      }, { status: "closed", status_tone: "danger", session_revision: revision + 2, runtime_health: "No active runtime" });
      const closed = {
        ...snapshot, ...terminal.payload, view_cursor: terminal.view_cursor, projection_version: terminal.result_projection_version,
      };
      // The dev server mounts twice in StrictMode. Compare a return with the first mount.
      const baseline = reads.length;
      let failReturn = retryRead;
      const withCommand = gap ? 1 : baseline + Number(retryRead);
      let releaseRead!: () => void;
      let releaseReplacement!: () => void;
      const held = new Promise<void>((resolve) => { releaseRead = resolve; });
      const replacement = new Promise<void>((resolve) => { releaseReplacement = resolve; });
      await page.route((url) => url.pathname === `/api/v1/views/worker_detail/${session}`, async (route) => {
        if (new URL(route.request().url()).searchParams.has("reconcile_client_command_id")) {
          if (failReturn) return route.fulfill({ status: 503, json: {} });
          await held;
          await route.fulfill({ json: { ...closed, command_receipts: [ids] } });
        } else {
          await replacement;
          await route.fulfill({ json: closed });
        }
      });
      const pending = page.locator(".studio-composer .pending-count");
      const input = page.getByRole("textbox", { name: "Continue with this worker", includeHidden: true });
      const workerStreams = async () => (await events.inspectSources())
        .filter(({ url }) => new URL(url, page.url()).pathname === `/api/v1/views/worker_detail/${session}/events`);
      try {
        if (gap) {
          await events.emitLatest("projection_delta", terminal);
        } else {
          if (source === "the round rail") {
            await page.getByRole("button", { name: "任务与轮次" }).tap();
            await page.getByRole("link", { name: "返回任务列表" }).tap();
          } else {
            await page.getByRole("button", { name: "打开导航菜单" }).tap();
            await page.getByRole("dialog").getByRole("link", { name: "任务交付" }).tap();
          }
          if (landscape) await page.setViewportSize(landscape);
          const reopen = page.getByRole("button", { name: /Open Worker session-local-01 for/ });
          await expect(reopen).toBeVisible();
          expect(await page.evaluate(() => performance.timeOrigin)).toBe(origin);
          await expect.poll(async () => (await workerStreams()).at(-1)?.readyState).toBe(2);
          await reopen.tap();
        }
        if (failReturn) {
          const retry = page.getByRole("button", { name: "Retry Worker detail" });
          await expect(retry).toBeVisible();
          failReturn = false;
          await retry.tap();
        }
        await expect.poll(() => reads.length).toBe(baseline + withCommand);
        for (const url of reads.slice(baseline)) {
          expect(new URL(url).searchParams.getAll("reconcile_client_command_id")).toEqual(keys);
        }
        await page.getByRole("button", { name: "对话与过程" }).tap();
        // A reconnect notice must leave the pending count and controls on screen.
        const send = page.getByRole("button", { name: "Send", exact: true });
        const expectControls = async () => {
          const notice = page.getByRole("status").filter({ hasText: "Worker detail" });
          await expect(notice).toBeInViewport({ ratio: 1 });
          await expect(pending).toHaveText("1 pending");
          await expect(pending).toBeInViewport({ ratio: 1 });
          await expect(input).toBeInViewport({ ratio: 1 });
          await expect(send).toBeInViewport({ ratio: 1 });
        };
        await expectControls();
        if (gap) {
          await page.setViewportSize({ width: 568, height: 320 });
          await expectControls();
          await expect(page.locator(".worker-execution-scroll")).toBeInViewport({ ratio: 1 });
          await page.setViewportSize({ width: 390, height: 844 });
        }
        await input.fill("Unsent while reconnecting");
        sendReceipt();
        await expect(pending).toHaveCount(0);
        // The composer disappearing on close would make the pending check pass by itself.
        const active = page.getByText(/Active · Generation/);
        await expect(active).toHaveCount(1);
        await expect(send).toBeDisabled();
        releaseRead();
        await expect.poll(() => reads.length).toBe(baseline + withCommand + 1);
        expect(new URL(reads.at(-1)!).search).toBe("");
        // The obsolete snapshot also says closed. Only its replacement may change the UI.
        await expect(active).toHaveCount(1);
        await expect(input).toBeEditable();
        await expect(send).toBeDisabled();
        await expect(send).toBeInViewport({ ratio: 1 });
      } finally {
        sendReceipt();
        releaseRead();
        releaseReplacement();
      }
      await expect(page.getByText("会话已关闭，仅可查看对话。")).toBeInViewport({ ratio: 1 });
      const draft = page.getByRole("textbox", { name: "会话草稿（只读）" });
      await expect(draft).toBeInViewport({ ratio: 1 });
      await expect(draft).toHaveValue("Unsent while reconnecting");
      await expect(draft).toHaveJSProperty("readOnly", true);
      await expect(input).toHaveCount(0);
      await expect(page.getByRole("button", { name: "Send", includeHidden: true })).toHaveCount(0);
      await page.getByRole("button", { name: "交付产物" }).tap();
      await expect(badge).toHaveText("Accepted");
      const toggle = page.getByText("运行诊断", { exact: true });
      const drawer = page.getByRole("region", { name: "运行诊断", exact: true });
      const runtime = drawer.locator(".studio-runtime");
      await expect(toggle).toBeInViewport({ ratio: 1 });
      await toggle.tap();
      await expect(runtime).toContainText("No active runtime · Generation");
      await expect(runtime).toBeInViewport({ ratio: 1 });
      if (landscape) {
        const last = await swipeDiagnostics(page, drawer);
        // Switching panes preserves the reading position. Only reopening resets it.
        const position = await drawer.evaluate(el => el.scrollTop);
        for (const pane of ["对话与过程", "任务与轮次"]) {
          await page.getByRole("button", { name: pane }).tap();
          await expect(drawer).toBeHidden();
          await page.getByRole("button", { name: "交付产物" }).tap();
          await expect(drawer).toHaveJSProperty("scrollTop", position);
          await expect(last).toBeInViewport({ ratio: 1 });
        }
        await expect(toggle).toBeInViewport({ ratio: 1 });
        await toggle.tap();
        await expect(drawer).toBeHidden();
        await toggle.tap();
        await expect(last).toBeVisible();
        await expect(drawer).toHaveJSProperty("scrollTop", 0);
        await expect(runtime).toBeInViewport({ ratio: 1 });
      }
      await expect.poll(async () => (await workerStreams())
        .filter((source) => source.readyState === 1)
        .map(({ url }) => new URL(url, page.url()).searchParams.get("cursor")))
        .toEqual([`${snapshot.view_epoch}:${terminal.view_cursor}`]);
      expect(reads).toHaveLength(baseline + withCommand + 1);
      expect(await page.evaluate(() => performance.timeOrigin)).toBe(origin);
      expect(keys).toHaveLength(1);
    });
  }
  test("preserves the exact unknown decision during a silent reconnect and never retries automatically", async ({ page }) => {
    await page.clock.install();
    await mockFrontier(page);
    const events = await installFrontierEventHarness(page);
    const requests: Record<string, unknown>[] = [];
    await page.route("**/api/v1/tasks/task-switchback-counter/accept", async (route) => {
      requests.push(route.request().postDataJSON());
      if (requests.length === 1) return route.abort("failed");
      await route.fulfill({ status: 202, json: { command_id: "command-task-accept", status: "accepted" } });
    });
    await page.goto("/workers/session-local-01");
    const accept = page.getByRole("button", { name: "Accept", exact: true });
    await accept.tap();
    const retry = page.getByRole("button", { name: "Retry Task decision" });
    await expect(retry).toBeEnabled();
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    const detail = "/api/v1/views/worker_detail/session-local-01";
    await page.route((url) => url.pathname === detail, async (route) => {
      await held;
      await route.fallback();
    }, { times: 1 });
    const check = page.waitForRequest((req) => new URL(req.url()).pathname === detail);
    try {
      await page.clock.fastForward(45_000);
      expect(new URL((await check).url()).searchParams.get("reconcile_client_command_id"))
        .toBe(requests[0].idempotency_key);
      await expect(retry).toBeDisabled();
    } finally {
      release();
    }
    await expect.poll(async () => (await events.inspectSources()).at(-1)?.readyState).toBe(1);
    await expect(retry).toBeEnabled();
    await expect(accept).toBeDisabled();
    expect(requests).toHaveLength(1);
    await retry.tap();
    await expect.poll(() => requests.length).toBe(2);
    expect(requests[1]).toEqual(requests[0]);
  });
  test("updates Runtime in place and keeps the draft read-only across panes", async ({ page }) => {
    await verifySessionClose(page, "phone");
  });
  test("keeps the phone read-only when Draining arrives before the close response", async ({ page }) => {
    await verifySessionClose(page, "phone", "event-first");
  });
  test("resumes after the close snapshot already includes Draining", async ({ page }) => {
    await verifySessionClose(page, "phone", "snapshot-first");
  });
  test("waits for an authoritative snapshot when the Draining event is missing", async ({ page }) => {
    await verifySessionClose(page, "phone", "skip-draining");
  });
  test("recovers a silently lost final event from a later heartbeat on the phone", async ({ page }) => {
    await verifySessionClose(page, "phone", "skip-final");
  });
  test("recovers cleanup on a silent open stream after the ordinary close read", async ({ page }) => {
    await verifySessionClose(page, "phone", "silent");
  });
});

async function verifySessionClose(
  page: Page,
  layout: "desktop" | "phone",
  order: "receipt-first" | "event-first" | "snapshot-first" | "skip-draining" | "skip-final" | "silent" = "receipt-first",
) {
  if (order === "silent") await page.clock.install();
  const phone = layout === "phone";
  const activate = (button: Locator) => phone ? button.tap() : button.click();
  const tapPane = (name: string) => page.getByRole("button", { name, exact: true }).tap();
  await mockFrontier(page);
  const events = await installFrontierEventHarness(page);
  const session = "session-local-03";
  const detailPath = `/api/v1/views/worker_detail/${session}`;
  const reads = watchDetailReads(page, session);
  let snapshot = productionWorkerSnapshot(session);
  await page.route((url) => url.pathname === detailPath, (route) => route.fulfill({ json: snapshot }));
  const { data } = snapshot;
  expect(data.bound_task_id).toBeTruthy();
  expect(data.active_worker_run_id).toBeTruthy();
  expect(data.session_revision).not.toBe(data.task_revision);
  let eligibilityRead = false;
  const requests: unknown[] = [];
  let release!: () => void;
  const response = new Promise<void>((resolve) => { release = resolve; });
  await page.route(`**/api/v1/worker-sessions/${session}/close`, async (route) => {
    if (route.request().method() === "GET") {
      eligibilityRead = true;
      return route.fulfill({ json: { worker_session_id: session, session_revision: data.session_revision, can_close: true } });
    }
    expect(route.request().method()).toBe("POST");
    requests.push(route.request().postDataJSON());
    await response;
    return route.fulfill({ json: { worker_session_id: session, closed_revision: data.session_revision + 1 } });
  });
  await page.goto(`/workers/${session}`);
  await expect(page.getByLabel("Execution status")).toContainText("TaskAccepted");
  if (phone) await tapPane("对话与过程");
  const originalDocument = await page.evaluate(() => performance.timeOrigin);
  const composer = page.getByRole("textbox", { name: "Continue with this worker", includeHidden: true });
  const runtime = (health: string) => page.getByText(`${health} · Generation ${data.runtime_generation}`, { exact: true });
  const draft = page.getByRole("textbox", { name: "会话草稿（只读）", includeHidden: true });
  async function expectReadOnly() {
    await expect(draft).toHaveValue("Keep this draft for copying");
    await expect(draft).toHaveJSProperty("readOnly", true);
    await expect(draft).toBeEnabled();
    await expect(composer).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Send", includeHidden: true })).toHaveCount(0);
  }

  function advance(health: "Draining" | "No active runtime") {
    const delta = workerDelta(snapshot, {
      status: "closed", status_tone: "danger",
      session_revision: snapshot.data.session_revision + 1, runtime_health: health,
    });
    snapshot = {
      ...snapshot, ...delta.payload,
      view_cursor: delta.view_cursor, projection_version: delta.result_projection_version,
    };
    return delta;
  }

  async function publish(health: "Draining" | "No active runtime") {
    const sources = await events.inspectSources();
    const readCount = reads.length;
    await events.emitLatest("projection_delta", advance(health));
    await expect(runtime(health)).toBeInViewport({ ratio: 1 });
    await expect(page.locator(".studio-task-header .status-badge")).toHaveText("Accepted");
    await expectReadOnly();
    await expect(close).toHaveCount(0);
    // A fallback GET could recover the same state while replacing the stream.
    expect(reads).toHaveLength(readCount);
    expect(await events.inspectSources()).toEqual(sources);
  }

  async function recoverGap() {
    const lostFinal = order === "skip-final" || order === "silent";
    if (order === "skip-final") await publish("Draining");
    else if (!lostFinal) advance("Draining");
    const final = advance("No active runtime");
    let releaseRead!: () => void;
    const held = new Promise<void>((resolve) => { releaseRead = resolve; });
    await page.route((url) => url.pathname === detailPath, async (route) => {
      await held;
      await route.fallback();
    }, { times: 1 });
    const recovery = page.waitForRequest((req) => new URL(req.url()).pathname === detailPath);
    try {
      if (order === "silent") {
        await page.clock.fastForward(45_000);
      } else if (lostFinal) {
        await events.emitLatest("projection_heartbeat", {
          schema_version: "frontier.projection_heartbeat.v1",
          view_type: snapshot.view_type, view_id: session,
          view_epoch: snapshot.view_epoch, view_cursor: snapshot.view_cursor,
        });
      } else {
        await events.emitLatest("projection_delta", final);
      }
      expect((await recovery).method()).toBe("GET");
      await expect(runtime(lostFinal ? "Draining" : "Awaiting refresh")).toBeInViewport({ ratio: 1 });
      await expect(runtime("No active runtime")).toHaveCount(0);
      await expectReadOnly();
    } finally {
      releaseRead();
    }
    await expect(runtime("No active runtime")).toBeInViewport({ ratio: 1 });
    await expect.poll(async () => (await events.inspectSources()).slice(initial.length - 1)
      .map((source) => source.readyState)).toEqual([2, 2, 1]);
    const resumed = new URL((await events.inspectSources()).at(-1)!.url, page.url());
    expect(resumed.pathname).toBe(detailPath + "/events");
    expect(resumed.searchParams.get("cursor")).toBe(`${snapshot.view_epoch}:${snapshot.view_cursor}`);
  }

  await composer.fill("Keep this draft for copying");
  if (phone) await tapPane("交付产物");
  const diagnostics = page.getByText("运行诊断", { exact: true });
  await activate(diagnostics);
  const close = page.getByRole("button", { name: "关闭会话" });
  await expect(close).toBeVisible();
  expect(eligibilityRead).toBe(true);
  await expect.poll(async () => (await events.inspectSources()).at(-1)?.readyState).toBe(1);
  const initial = await events.inspectSources();
  const initialReads = reads.length;
  await activate(close);
  expect(requests).toHaveLength(0);
  await activate(page.getByRole("button", { name: "确认关闭" }));
  const refresh = page.waitForResponse((res) =>
    res.request().method() === "GET" && new URL(res.url()).pathname === detailPath);
  try {
    await expect(page.getByText("正在关闭会话…")).toBeVisible();
    if (order === "event-first") await publish("Draining");
    // The close GET can include a state the original stream never delivered.
    if (order === "snapshot-first" || order === "silent") advance("Draining");
    if (!phone) {
      await diagnostics.click();
      await expect(page.locator('section[aria-label="Diagnostics"]')).toHaveCount(0);
      await diagnostics.click();
      await expect(page.getByText("正在关闭会话…")).toBeVisible();
    }
    await expect(page.getByRole("button", { name: "重试关闭" })).toHaveCount(0);
  } finally {
    release();
  }
  await expect(page.getByText("会话已关闭", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "重试关闭" })).toHaveCount(0);
  await expect(page.locator(".studio-task-header .status-badge")).toHaveText("Accepted");
  const refreshed = await refresh;
  expect(refreshed.ok()).toBe(true);
  const draining = order === "event-first" || order === "snapshot-first" || order === "silent";
  expect(await refreshed.json()).toMatchObject({
    view_cursor: snapshot.view_cursor,
    data: { session_revision: snapshot.data.session_revision, runtime_health: snapshot.data.runtime_health },
  });
  await expect(runtime(draining ? "Draining" : "Awaiting refresh")).toBeInViewport({ ratio: 1 });
  await expectReadOnly();
  const notice = page.getByText("会话已关闭，仅可查看对话。");
  if (!phone) {
    await expect(notice).toBeVisible();
    await diagnostics.click();
    await diagnostics.click();
    await expect(page.getByText("会话已关闭", { exact: true })).toBeVisible();
  }

  // Reconnect at the latest trusted cursor, even when the first event beat the POST response.
  await expect.poll(async () => (await events.inspectSources()).slice(initial.length - 1)
    .map((source) => source.readyState)).toEqual([2, 1]);
  const stream = new URL((await events.inspectSources()).at(-1)!.url, page.url());
  expect(stream.pathname).toBe(detailPath + "/events");
  expect(stream.searchParams.get("cursor")).toBe(`${snapshot.view_epoch}:${snapshot.view_cursor}`);
  // A successful close always triggers one detail read, even on a healthy stream.
  expect(reads).toHaveLength(initialReads + 1);
  const gap = order === "skip-draining" || order === "skip-final" || order === "silent";
  if (gap) {
    await recoverGap();
  } else {
    if (order === "receipt-first") await publish("Draining");
    await publish("No active runtime");
  }
  await expect(page.getByText("会话已关闭", { exact: true })).toBeVisible();
  // Keep diagnostics open until cleanup is visible, then switch back to the conversation.
  if (phone) await tapPane("对话与过程");
  await expect(notice).toBeVisible();
  await expect(draft).toBeInViewport({ ratio: 1 });
  await expectReadOnly();
  if (phone) await tapPane("交付产物");
  await expect(runtime("No active runtime")).toBeInViewport({ ratio: 1 });
  expect(await page.evaluate(() => performance.timeOrigin)).toBe(originalDocument);
  expect(reads).toHaveLength(initialReads + (gap ? 2 : 1));
  expect(requests).toEqual([{ expected_session_revision: data.session_revision, idempotency_key: expect.any(String) }]);
}

function workerDelta(
  snapshot: ReturnType<typeof productionWorkerSnapshot>,
  changes: Partial<WorkerDetailData>,
  actions: typeof snapshot.available_actions = [],
): ProjectionDelta<WorkerDetailData> {
  return {
    schema_version: "frontier.projection_delta.v1",
    delta_id: `worker-update-${snapshot.view_cursor}`,
    view_type: "worker_detail",
    view_id: snapshot.view_id,
    view_epoch: snapshot.view_epoch,
    view_cursor: snapshot.view_cursor + 1,
    base_projection_version: snapshot.projection_version,
    result_projection_version: snapshot.projection_version + 1,
    event_type: "view.entity_upserted.v1",
    critical: true,
    source_refs: [{ type: "worker_session", id: snapshot.view_id }],
    payload: {
      data: { ...snapshot.data, ...changes },
      available_actions: actions,
      related_refs: snapshot.related_refs,
    },
  };
}

test("keeps a terminal Task Session interactive and retries safely", async ({ page }) => {
  await mockFrontier(page);
  await installFrontierEventHarness(page);
  const requests: Array<Record<string, unknown>> = [];
  let attempt = 0;
  await page.route("**/api/v1/worker-sessions/session-local-03/follow-up", async (route) => {
    attempt += 1;
    requests.push(route.request().postDataJSON());
    if (attempt === 1) return route.abort("connectionreset");
    return route.fulfill({ status: 202, contentType: "application/json", body: JSON.stringify({ command_id: "command-browser", status: "accepted" }) });
  });
  await page.goto("/workers/session-local-03");
  await expect(page.getByLabel("Execution status")).toContainText("TaskAccepted");
  await page.getByRole("textbox", { name: "Continue with this worker" }).fill("Explain the final patch");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(page.getByRole("alert")).toContainText("Delivery status is unknown");
  await page.getByRole("button", { name: "Retry" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Command accepted" })).toBeVisible();
  expect(requests).toHaveLength(2);
  expect(requests[1].idempotency_key).toBe(requests[0].idempotency_key);
  expect(requests[1].expected_session_revision).toBe(14);
});

test("reconnects the Worker stream from its durable cursor", async ({ page }) => {
  await mockFrontier(page);
  const eventRequests: string[] = [];
  await page.route("**/api/v1/views/worker_detail/session-local-01/events?cursor=*", async (route) => {
    eventRequests.push(route.request().url());
    return route.fulfill({
      status: 200,
      headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" },
      body: ": stream closed for reconnect test\n\n",
    });
  });
  await page.goto("/workers/session-local-01");
  await expect.poll(() => eventRequests.length, { timeout: 5_000 }).toBeGreaterThan(1);
  expect(eventRequests.every((url) => url.endsWith("cursor=1%3A4"))).toBe(true);
});

test("blocks content actions for an integrity failure", async ({ page }) => {
  await mockFrontier(page);
  await page.goto("/artifacts/artifact-checksum-failed");
  await expect(page.getByRole("alert")).toContainText("Checksum verification failed");
  await expect(page.getByRole("link", { name: "Download artifact" })).toHaveCount(0);
  await expect(page.getByLabel("Artifact provenance")).toContainText("run-03");
});
