import { expect, test, type Page } from "@playwright/test";
import { createHash } from "node:crypto";
import { displayPart, timelineTurn } from "../src/projections/testdata/workerFixtures";
import { installFrontierEventHarness, mockFrontier, productionWorkerSnapshot } from "./frontierMock";

const worker = "session-local-01";
const task = "task-switchback-counter";
const snapshot = productionWorkerSnapshot(worker);
const taskTitle = "运营支持工单首次响应与服务质量复核";
const title = "服务质量与响应报告";
const longLabel = "regional_support_first_response_".repeat(6) + "verified.md";
const historyOutput = "历史样本已核对\n" + "明细\n".repeat(120) + "[truncated]\n" + "明细\n".repeat(120) + "验证结束";
const changedFiles = Array.from({ length: 4 }, (_, index) =>
  `internal/reports/${"first_response_".repeat(12)}channel_${index + 1}.go`);

async function installStudio(page: Page, kind: "report" | "patch" | "empty-patch" = "report", currentReviewState?: () => string | undefined, lines?: "current" | "stale") {
  await mockFrontier(page);
  await installFrontierEventHarness(page);
  const type = kind === "empty-patch" ? "patch" : kind;
  const files = kind === "empty-patch" ? [] : changedFiles;
  const reports = [1, 2].map((version) => {
    const content = type === "report"
      ? `# ${title}\n\n## 执行摘要\n\n第 ${version} 版正文。\n\n## 证据与结论\n\n` +
        "报告提供可复核的窗口、场景和统计口径。\n\n".repeat(7) +
        (version === 1 ? "核对中。```markdown\n已完成\n```\n\nNo files changed.\n\n" : "") +
        "## Verification Appendix\n- Command withheld (completed, exit code 0) · `" +
        (version === 1 ? "5d7963c4f471e142" : "3e23e8160039594a") + "`\n"
      : files.map((path, index) => `diff --git a/${path} b/${path}\n--- a/${path}\n+++ b/${path}\n@@ -1 +1 @@\n-return 0\n+return ${version}\n` +
        (lines && index === 2 ? "@@ -12 +12 @@\n-check()\n+return nil\n" : "")).join("");
    const artifact_id = `artifact-studio-${version}`;
    const summary = {
      artifact_id, task_id: task, type, label: type === "report" ? longLabel : "四渠道统计逻辑变更",
      worker_run_id: version === 1 ? "run-studio-old" : snapshot.data.active_worker_run_id!,
      agent_turn_id: version === 1 ? "turn-studio-old" : snapshot.data.active_agent_turn_id!,
      generated_at: `2026-11-30T00:0${version}:30Z`, runtime_generation: snapshot.data.runtime_generation,
      completeness: "complete" as const, size_bytes: Buffer.byteLength(content),
      checksum: "sha256:" + createHash("sha256").update(content).digest("hex"),
    };
    return { summary, content };
  });
  const turns = reports.map(({ summary }, index) => timelineTurn({
    agent_turn_id: summary.agent_turn_id, worker_run_id: summary.worker_run_id,
    display_stream_id: `display-studio-${index}`,
    started_at: `2026-11-30T00:0${index + 1}:00Z`, terminal_at: summary.generated_at,
    latest_checkpointed_at: summary.generated_at,
    prompt: index ? "补齐各渠道样本与统计口径" : "分析各个渠道的首次响应表现，并输出可复查的报告。",
    parts: [
      displayPart({ part_id: `tool-${index}-1`, ordinal: 0, part_type: "tool", payload: { title: "读取渠道数据", duration_ms: 24 } }),
      displayPart({ part_id: `tool-${index}-2`, ordinal: 1, part_type: "tool", payload: {
        title: "核对样本", duration_ms: 31, output: index ? "当前样本已更新" : historyOutput, output_truncated: !index,
        tool_call_ref: index ? "3e23e8160039594a" : "5d7963c4f471e142", exit_code: 0,
      } }),
      displayPart({ part_id: `artifact-part-${index}`, ordinal: 2, part_type: "artifact", payload: {
        artifact_id: summary.artifact_id, type, label: "打开冻结产物",
      } }),
    ],
  })).reverse();
  await page.route(`**/api/v1/views/worker_detail/${worker}`, (route) => route.fulfill({ json: {
    ...snapshot,
    related_refs: reports.map(({ summary }) => ({
      type: "artifact_detail", id: summary.artifact_id, href: `/api/v1/views/artifact_detail/${summary.artifact_id}`,
    })),
    data: { ...snapshot.data, artifacts: reports.map((report) => report.summary), timeline_groups: turns },
  } }));
  await page.route(`**/api/v1/views/task_summary/${task}`, (route) => route.fulfill({ json: {
    view_type: "task_summary", view_id: task, data: { task_id: task, title: taskTitle },
  } }));
  for (const { summary, content } of reports) {
    const older = summary.artifact_id === reports[0].summary.artifact_id;
    const outcome = content ? "online" : "empty";
    if (kind === "empty-patch") {
      await page.route(`**/api/v1/tasks/${task}/artifacts/${summary.artifact_id}/patch-review`, (route) =>
        route.fulfill({ status: 404, json: { code: "target_unavailable" } }));
    } else if (type === "patch") {
      await page.route(`**/api/v1/tasks/${task}/artifacts/${summary.artifact_id}/patch-review`, (route) => route.fulfill({ json: {
        schema_version: "gateway.patch_review.v1", reviewer: "argus", task_id: task, task_revision: older ? 4 : lines === "current" ? snapshot.data.task_revision : 6,
        artifact_id: summary.artifact_id, artifact_sha256: summary.checksum.slice(7), worker_run_id: summary.worker_run_id,
        review_id: "patch-" + (older ? "a" : "b").repeat(64), previous_review_id: older ? "" : "patch-" + "a".repeat(64),
        policy_sha256: "c".repeat(64), result_sha256: (older ? "d" : "e").repeat(64), source_sha256: "f".repeat(64),
        profile: "patch-pi.v1", dimensions: ["correctness"], base_commit: "1".repeat(40),
        coverage: older ? "complete" : "partial", assessment: older ? "findings" : "inconclusive",
        findings: older ? [{ path: changedFiles[0], side: "new", line: 1, severity: "medium", summary: "检查返回值。" }] : lines ? [
          { path: changedFiles[2], side: "old", line: 12, severity: "high", summary: "确认删除旧检查的影响。" },
          { path: changedFiles[2], side: "new", line: 12, severity: "high", summary: "此处遗漏了错误处理。" },
          { path: changedFiles[3], side: "file", line: 0, severity: "low", summary: "需要核对整个文件。" },
          { path: changedFiles[3], side: "new", line: 8, severity: "low", summary: "折叠范围外。" },
        ] : [],
      } }));
    }
    await page.route(`**/api/v1/tasks/${task}/artifacts/${summary.artifact_id}/delivery-review`, (route) => {
      if (type === "patch") return route.fulfill({ status: 404, json: { code: "target_unavailable" } });
      const state = older ? undefined : currentReviewState?.();
      if (state) return route.fulfill({ status: 404, json: { code: "target_unavailable", review_status: {
        state, artifact_id: summary.artifact_id, worker_run_id: summary.worker_run_id, artifact_sha256: summary.checksum.slice(7),
      } } });
      return route.fulfill({ json: {
        schema_version: "gateway.delivery_review.v1", reviewer: "argus", artifact_id: summary.artifact_id,
        worker_run_id: summary.worker_run_id, artifact_sha256: summary.checksum.slice(7),
        expected_task_revision: older ? 4 : 6, review_run_id: `argus-${summary.artifact_id}`,
        review_result_sha256: "b".repeat(64), recorded_at: summary.generated_at,
        verdict: older ? "rework_required" : "passed",
        findings: older ? [{ code: "missing-coverage", summary: "说明数据覆盖范围。" }] : [],
      } });
    });
    await page.route(`**/api/v1/views/artifact_detail/${summary.artifact_id}`, (route) => route.fulfill({ json: {
      schema_version: "frontier.projection_snapshot.v1", view_type: "artifact_detail", view_id: summary.artifact_id,
      tenant_id: "tenant-local", view_epoch: 1, view_cursor: 1, projection_version: 1,
      query_fingerprint: summary.artifact_id, generated_at: summary.generated_at,
      available_actions: [{ action: "artifact.download", target_id: summary.artifact_id, expected_revision: 1 }],
      related_refs: [], data: {
        ...summary, content, availability: outcome, download_url: `/api/v1/artifacts/${summary.artifact_id}/content`,
        review_manifest: {
          schema_version: "artifact.review_manifest.v1", outcome, renderable: outcome === "online", download_allowed: true,
          media_type: type === "report" ? "text/markdown" : "text/x-diff", content_size_bytes: summary.size_bytes, diagnostics: [],
        },
      },
    } }));
  }
  await page.goto(`/workers/${worker}`);
  await page.getByRole("radio", { name: "浅色主题" }).check();
  await expect(page.getByRole("heading", { name: taskTitle })).toBeVisible();
  if (type === "report") await expect(page.getByRole("heading", { name: title })).toBeVisible();
  return reports.map(({ summary }) => summary);
}

async function expectNoHorizontalOverflow(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual((await page.viewportSize())!.width);
}

async function checkHistoricalOutput(page: Page, narrow = false) {
  const workbench = page.getByLabel("Artifact workbench");
  const appendix = workbench.getByRole("heading", { level: 2, name: "Verification Appendix" });
  await workbench.getByRole("navigation", { name: "报告目录" }).getByRole("button", { name: "Verification Appendix" }).click();
  await expect(appendix).toBeFocused();
  await expect(workbench.locator(".report-markdown")).toContainText("No files changed.");
  await expect(workbench.locator(".report-markdown pre")).not.toContainText("Verification Appendix");
  const entry = workbench.getByRole("listitem").filter({ hasText: "5d7963c4f471e142" });
  await expect(entry).toContainText("exit code 0");
  // Focusing only the heading can leave the exit code below the review footer.
  await expect(entry).toBeInViewport({ ratio: 1 });
  await expect(appendix).toBeInViewport({ ratio: 1 });
  expect(await entry.evaluate(el => el.scrollWidth <= el.clientWidth && !el.closest("pre"))).toBe(true);
  const provenance = page.getByText("产物溯源", { exact: true });
  // Keep the full outline row on screen, including the disclosure on its right.
  await expect(provenance).toBeInViewport({ ratio: 1 });
  await provenance.click();
  const artifact = page.locator(".workbench-provenance");
  await expect(artifact.getByText("run-studio-old", { exact: true })).toBeInViewport({ ratio: 1 });
  await expect(artifact.getByText("turn-studio-old", { exact: true })).toBeInViewport({ ratio: 1 });
  await provenance.click();
  if (narrow) await page.getByRole("button", { name: "对话与过程", exact: true }).click();
  const timeline = page.getByLabel("Worker timeline");
  await timeline.getByText("执行详情").click();
  await expect(timeline.getByText("run-studio-old", { exact: true })).toBeVisible();
  await expect(timeline.getByText("turn-studio-old", { exact: true })).toBeVisible();
  await expect(timeline.getByText("核对样本")).toBeHidden();
  await timeline.getByText("2 个执行步骤").click();
  await expect(timeline.getByText("历史样本已核对")).toBeHidden();
  await timeline.getByText("核对样本").click();
  await expect(timeline.getByText("5d7963c4f471e142", { exact: true })).toBeVisible();
  await expect(timeline.getByText("退出码", { exact: true }).locator("..").locator("dd")).toHaveText("0");
  await expect(timeline.getByText("输出片段（已截断）", { exact: true })).toBeVisible();
  await expect(timeline.getByText("3e23e8160039594a")).toHaveCount(0);
  const preview = timeline.getByRole("region", { name: "输出片段（已截断） 5d7963c4f471e142" });
  await expect(preview).toBeVisible();
  expect(await preview.textContent()).toBe(historyOutput);
  const end = timeline.getByRole("button", { name: "跳到末尾" });
  await end.focus();
  await end.press("Enter");
  await expect(preview).toBeFocused();
  expect(await preview.evaluate(el => el.scrollTop > 0 && el.scrollHeight - el.clientHeight - el.scrollTop < 1)).toBe(true);
  await timeline.getByRole("button", { name: "跳到开头" }).click();
  await expect(preview).toBeFocused();
  expect(await preview.evaluate(el => el.scrollTop)).toBe(0);
  await expect(timeline.getByText("当前样本已更新")).toHaveCount(0);
}

test.describe("landscape report", () => {
  test.use({ isMobile: true, hasTouch: true });

  for (const [width, height] of [[568, 320], [740, 360], [844, 390]]) {
    test(`keeps the appendix clear of expanded provenance at ${width}×${height}`, async ({ page }) => {
      await page.setViewportSize({ width, height });
      await installStudio(page);
      const workbench = page.getByLabel("Artifact workbench");
      await workbench.getByText("产物溯源", { exact: true }).tap();
      await expect(workbench.locator(".workbench-provenance")).toBeVisible();
      const outline = workbench.getByRole("navigation", { name: "报告目录" });
      const jump = outline.getByRole("button", { name: "Verification Appendix" });
      // Leave the button's bottom edge visible when the browser aligns it with the scrollport.
      await jump.evaluate((el) => el.scrollIntoView({ block: "end", inline: "nearest" }));
      await expect(jump).toBeInViewport({ ratio: 1 });
      const button = (await jump.boundingBox())!;
      expect(Math.ceil(button.y + button.height)).toBeLessThan(height);
      await jump.tap();

      const heading = workbench.getByRole("heading", { name: "Verification Appendix" });
      const entry = workbench.getByRole("listitem").filter({ hasText: "3e23e8160039594a" });
      await expect(heading).toBeFocused();
      await expect(heading).toBeInViewport({ ratio: 1 });
      await expect(entry).toContainText("Command withheld (completed, exit code 0)");
      await expect(entry).toBeInViewport({ ratio: 1 });
      // Intersection alone does not detect an overlapping sticky toolbar.
      const bar = (await outline.boundingBox())!;
      expect((await heading.boundingBox())!.y).toBeGreaterThanOrEqual(bar.y + bar.height);
      const accept = page.getByRole("button", { name: "Accept", exact: true });
      await accept.scrollIntoViewIfNeeded();
      await expect(accept).toBeInViewport({ ratio: 1 });
    });
  }
});

test("keeps the deliverable dominant at 1440 and locks historical decisions", async ({ page }, info) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await installStudio(page);
  await expect(page.getByText("Argus review passed.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Accept", exact: true })).toBeInViewport();
  await expect(page.getByRole("heading", { name: title })).toBeInViewport();
  await expect(page.getByLabel("Execution status")).toBeHidden();
  await expect.poll(async () => (await page.locator(".studio-stage").boundingBox())!.width).toBeGreaterThan(800);
  await page.screenshot({ path: info.outputPath("studio-1440.png") });

  const rounds = page.getByRole("navigation", { name: "Conversation turns" });
  await rounds.getByRole("button", { name: "Turn 1 Completed" }).click();
  await expect(page.getByText("历史交付 · 只读")).toBeVisible();
  await expect(page.getByRole("button", { name: "Accept", exact: true })).toHaveCount(0);
  await expect(page.getByText("说明数据覆盖范围。")).toBeVisible();
  await checkHistoricalOutput(page);

  await rounds.getByRole("button", { name: "Turn 2 Completed" }).click();
  await page.getByLabel("Compare with").selectOption("artifact-studio-1");
  const compare = page.getByRole("region", { name: "Report version comparison" });
  await expect(compare.getByText("Base · Version 1").filter({ visible: true })).toBeVisible();
  await expect(compare.getByText("Current · Version 2").filter({ visible: true })).toBeVisible();
  await expectNoHorizontalOverflow(page);
  await page.screenshot({ path: info.outputPath("studio-1440-comparison.png") });
});

for (const width of [1440, 390]) {
  test(`keeps identical empty diffs bound to the selected delivery at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 960 });
    const [older, latest] = await installStudio(page, "empty-patch");
    const workbench = page.getByLabel("Artifact workbench", { exact: true });
    const version = workbench.getByLabel("Delivery version");
    const checksum = "sha256:" + createHash("sha256").update("").digest("hex");
    await expect(version).toHaveValue(latest.artifact_id);
    for (const item of [latest, older, latest]) {
      await version.selectOption(item.artifact_id);
      await expect(workbench.getByRole("link", { name: "Download artifact" }))
        .toHaveAttribute("href", `/api/v1/artifacts/${item.artifact_id}/content`);
      await expect(workbench.getByText("No code changes.", { exact: true })).toBeVisible();
      const provenance = workbench.getByText("产物溯源", { exact: true });
      await expect(provenance).toBeVisible();
      await provenance.click();
      const source = workbench.locator(".workbench-provenance");
      for (const value of [item.worker_run_id, item.agent_turn_id, checksum]) {
        await expect(source.getByText(value, { exact: true })).toBeVisible();
      }
      const localTime = await page.evaluate(ts => new Date(ts).toLocaleString(), item.generated_at);
      await expect(source.locator("time")).toHaveText(localTime);
      await expectNoHorizontalOverflow(page);
      await provenance.click();
    }
  });
}

test("switches three views and shows the inline comparison at 390 without overflow", async ({ page }, info) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await installStudio(page);
  const views = page.getByRole("navigation", { name: "Worker views" });
  await expect(views.getByRole("button", { name: "交付产物" })).toHaveAttribute("aria-pressed", "true");
  await expectNoHorizontalOverflow(page);
  await page.screenshot({ path: info.outputPath("studio-390.png") });
  const provenance = page.getByText("产物溯源", { exact: true });
  await provenance.click();
  const checksum = page.locator(".workbench-provenance").getByText(/^sha256:[a-f0-9]{64}$/);
  await expect(checksum).toBeVisible();
  expect(await checksum.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  await expectNoHorizontalOverflow(page);
  await provenance.click();
  await views.getByRole("button", { name: "对话与过程" }).click();
  await expect(page.getByLabel("Worker timeline")).toBeVisible();
  await expectNoHorizontalOverflow(page);
  await views.getByRole("button", { name: "任务与轮次" }).click();
  await expect(page.getByRole("navigation", { name: "Conversation turns" })).toBeVisible();
  await expectNoHorizontalOverflow(page);
  await page.getByRole("button", { name: "Turn 1 Completed" }).click();
  await expect(views.getByRole("button", { name: "交付产物" })).toHaveAttribute("aria-pressed", "true");
  await checkHistoricalOutput(page, true);
  await expectNoHorizontalOverflow(page);
  await views.getByRole("button", { name: "任务与轮次" }).click();
  await page.getByRole("button", { name: "Turn 2 Completed" }).click();
  await page.getByLabel("Compare with").selectOption("artifact-studio-1");
  const compare = page.getByRole("region", { name: "Report version comparison" });
  await expect(compare.locator(".studio-compare-inline")).toBeVisible();
  await expect(compare.locator(".studio-version-body").first()).toBeHidden();
  await expect(compare.getByText("说明数据覆盖范围。")).toBeVisible();
  await expect(compare.getByText("Argus review passed.")).toBeVisible();
  await expectNoHorizontalOverflow(page);
  await compare.scrollIntoViewIfNeeded();
  await page.screenshot({ path: info.outputPath("studio-390-comparison.png") });
});

test("refreshes a queued review on desktop", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  let state: string | undefined = "queued";
  await installStudio(page, "report", () => state);
  const review = page.getByRole("region", { name: "Argus 审核" });
  await expect(review.getByRole("status")).toHaveText("Argus 审核已排队。");
  state = undefined;
  await expect(review.getByRole("status")).toHaveText("Argus review passed.", { timeout: 7000 });
});

test("keeps a terminal review failure distinct on mobile", async ({ page }, info) => {
  await page.setViewportSize({ width: 390, height: 844 });
  let state = "retrying";
  await installStudio(page, "report", () => state);
  const review = page.getByRole("region", { name: "Argus 审核" });
  await expect(review.getByRole("status")).toHaveText("Argus 正在等待重试。");
  state = "failed";
  await expect(review.getByRole("alert")).toHaveText("Argus 审核失败，未生成回执。", { timeout: 7000 });
  await expectNoHorizontalOverflow(page);
  await review.scrollIntoViewIfNeeded();
  await page.screenshot({ path: info.outputPath("review-failure-390.png") });
});

test("keeps four long patch paths and the frozen patch comparison inside the canvas", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await installStudio(page, "patch");
  await expect(page.getByText("4 files", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Files", exact: true }).click();
  for (const path of changedFiles) {
    await expect(page.locator(".file-inventory").getByText(path, { exact: true })).toBeVisible();
  }
  await expectNoHorizontalOverflow(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Diff", exact: true }).click();
  await page.getByLabel("Compare with").selectOption("artifact-studio-1");
  const compare = page.getByRole("region", { name: "Patch version comparison" });
  await expect(compare.locator(".studio-compare-inline")).toBeVisible();
  await expectNoHorizontalOverflow(page);
});

test("retries the original frozen target after losing the rework response", async ({ page }) => {
  await installStudio(page);
  const attempts: Record<string, unknown>[] = [];
  await page.route(`**/api/v1/tasks/${task}/rework`, async route => {
    attempts.push(route.request().postDataJSON());
    if (attempts.length === 1) return route.abort("connectionreset");
    await route.fulfill({ status: 202, json: { command_id: "retry-rework-1", status: "accepted" } });
  });
  await page.getByRole("button", { name: "Request changes for this artifact" }).click();
  const message = "  Revise the selected report.\nPreserve the evidence.  ";
  await page.getByLabel("Request changes message").fill(message);
  await page.getByRole("button", { name: "Request changes", exact: true }).click();
  await page.getByRole("button", { name: "Retry Task decision" }).click();
  await expect.poll(() => attempts.length).toBe(2);
  expect(attempts[0]).toMatchObject({ target_artifact_id: "artifact-studio-2", message });
  expect(attempts[1]).toEqual(attempts[0]);
});

test("keeps history read-only and restores the same comparison after focused reading", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await installStudio(page);
  const history = page.getByRole("navigation", { name: "产物记录" });
  await history.getByRole("button", { name: /报告 · V1/ }).click();
  await expect(page.getByText("说明数据覆盖范围。")).toBeVisible();
  await expect(page.getByRole("button", { name: "Accept", exact: true })).toHaveCount(0);
  await history.getByRole("button", { name: /报告 · V2/ }).click();
  await expect(page.getByText("Argus review passed.")).toBeVisible();
  await page.getByRole("button", { name: "对照上一版" }).click();
  await page.getByRole("button", { name: "专注阅读" }).click();
  await expect(history).toBeHidden();
  await expect(page.getByLabel("Worker timeline")).toBeHidden();
  await expect(page.getByRole("region", { name: "Comparison version" })).toContainText("说明数据覆盖范围。");
  await expect(page.getByRole("region", { name: "Selected version" })).toContainText("Argus review passed.");
  await page.keyboard.press("Escape");
  await expect(history).toBeVisible();
  await expect(page.getByLabel("Worker timeline")).toBeVisible();
  await expect(page.getByLabel("Compare with")).toHaveValue("artifact-studio-1");
  await page.getByRole("button", { name: "Turn 2 Completed" }).click();
  await expect(history.getByRole("button", { name: /报告 · V2/ })).toBeVisible();
  await expect(history.getByRole("button", { name: /报告 · V1/ })).toHaveCount(0);
});

test("fits the report and task search in the phone viewport", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await installStudio(page);
  await expect(page.getByRole("heading", { name: title })).toBeInViewport();
  const focus = page.getByRole("button", { name: "专注阅读" });
  await focus.click();
  await expect(page.getByRole("button", { name: "Accept", exact: true })).toBeHidden();
  await expect(page.getByText("Argus review passed.")).toBeInViewport();
  await expect(page.getByRole("heading", { name: title })).toBeInViewport();
  await focus.click();
  await expect(page.getByRole("button", { name: "Accept", exact: true })).toBeInViewport();
  await page.getByRole("button", { name: "任务与轮次" }).click();
  await page.getByRole("button", { name: /报告 · V1/ }).click();
  await expect(page.getByText("历史交付 · 只读")).toBeVisible();
  await page.goto("/tasks");
  await page.getByRole("searchbox", { name: "搜索任务" }).fill("counter");
  await expect(page.getByRole("button", { name: /Open Worker session-local-01/ })).toBeInViewport();
  const cell = page.getByRole("cell", { name: "Repair counter boundary behavior task-switchback-counter", exact: true });
  expect((await cell.boundingBox())!.width).toBeGreaterThan(200);
  await expectNoHorizontalOverflow(page);
});

test("shows distinct advisory patch reviews on desktop and mobile without turning partial coverage into a pass", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await installStudio(page, "patch");
  await page.getByLabel("Compare with").selectOption("artifact-studio-1");
  const first = page.getByRole("region", { name: "Comparison version" });
  const next = page.getByRole("region", { name: "Selected version" });
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 844 });
    await expect(first.getByText("交付 r4")).toBeVisible();
    await expect(first.locator(".patch-observation").getByText("检查返回值。")).toBeVisible();
    await expect(first.locator(".finding-note").getByText("检查返回值。")).toHaveCount(1);
    await expect(first.getByText(changedFiles[0] + ":1 · 新行")).toBeVisible();
    await expect(next.getByText("交付 r6")).toBeVisible();
    await expect(next.getByText("部分覆盖，结论未定")).toBeVisible();
    await expect(next.getByText("检查返回值。")).toHaveCount(0);
    await expect(page.getByText("Argus review passed.")).toHaveCount(0);
    await next.getByText(/复审回执/).click();
    await expect(next.getByText("e".repeat(64), { exact: true })).toBeVisible();
    await expect(next.getByText("patch-" + "a".repeat(64), { exact: true })).toBeVisible();
    await expectNoHorizontalOverflow(page);
    await next.getByText(/复审回执/).click();
  }
});

for (const width of [1440, 390]) {
  test(`links an Argus finding to its Diff line and confirms only the selected rework at ${width}`, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 844 });
    await installStudio(page, "patch", undefined, "current");
    const attempts: Record<string, unknown>[] = [];
    await page.route(`**/api/v1/tasks/${task}/rework`, async route => {
      attempts.push(route.request().postDataJSON());
      if (attempts.length === 1) return route.abort("connectionreset");
      await route.fulfill({ status: 202, json: { command_id: "review-rework-1", status: "accepted" } });
    });
    const editor = page.getByLabel("Request changes message");
    await editor.fill("补一条回归测试。");
    if (width === 1440) await page.getByRole("button", { name: "Split", exact: true }).click();
    await page.getByRole("button", { name: "Files", exact: true }).click();
    const line = width === 390 ? "旧行" : "新行";
    const label = `${changedFiles[2]}:12 · ${line}`;
    const summary = width === 390 ? "确认删除旧检查的影响。" : "此处遗漏了错误处理。";
    await page.getByRole("button", { name: `定位 ${label}`, exact: true }).click();
    const diff = page.getByRole("region", { name: "Patch diff" });
    const note = diff.locator('.finding-note[data-active="true"]');
    await expect(note).toContainText(summary);
    await expect(note).toBeInViewport();
    await expect(note).toBeFocused();
    await expect(diff.getByText("Hunk 2/2")).toBeVisible();
    await expectNoHorizontalOverflow(page);
    await page.screenshot({ path: info.outputPath(`line-${width}.png`) });
    await note.getByRole("button", { name: `针对 ${label} 返工` }).click();
    await expect(editor).toBeFocused();
    await expect(editor).toHaveValue("补一条回归测试。");
    await expect(page.locator(".rework-target").getByText(summary, { exact: true })).toBeInViewport();
    await expect(page.locator(".finding-quote summary")).toContainText(`${line} 12`);
    await expect(page.locator(".rework-target")).toContainText(label);
    await expectNoHorizontalOverflow(page);
    await page.screenshot({ path: info.outputPath(`draft-${width}.png`) });
    await page.locator(".finding-quote summary").click();
    await expect(page.locator(".finding-quote").getByText("artifact-studio-2")).toBeVisible();
    await page.locator(".finding-quote summary").click();
    expect(attempts).toHaveLength(0);
    await page.getByRole("button", { name: "Request changes", exact: true }).click();
    await page.getByRole("button", { name: "Retry Task decision" }).click();
    await expect.poll(() => attempts.length).toBe(2);
    expect(attempts[0]).toMatchObject({
      target_artifact_id: "artifact-studio-2", expected_task_revision: snapshot.data.task_revision,
      message: `Argus · ${label} · high\n${summary}\n评审 ID patch-${"b".repeat(64)}\n\n补一条回归测试。`,
    });
    expect(attempts[1]).toEqual(attempts[0]);
  });
}

test("keeps comparison findings scoped, read-only on history and removable from a draft", async ({ page }) => {
  await installStudio(page, "patch", undefined, "current");
  await page.getByLabel("Compare with").selectOption("artifact-studio-1");
  const older = page.getByRole("region", { name: "Comparison version" });
  await older.getByRole("button", { name: /^定位 / }).click();
  await expect(older.locator(".finding-note")).toBeInViewport();
  await expect(older.getByRole("button", { name: /返工/ })).toHaveCount(0);
  const chosen = page.getByRole("region", { name: "Selected version" });
  await chosen.locator(".patch-observation").getByRole("button", { name: /新行 返工/ }).click();
  await expect(page.getByRole("button", { name: "Request changes", exact: true })).toBeEnabled();
  await page.getByRole("button", { name: "Clear", exact: true }).click();
  await expect(page.getByRole("button", { name: "Request changes", exact: true })).toBeDisabled();
  await chosen.locator(".patch-observation").getByRole("button", { name: /旧行 返工/ }).click();
  await page.getByLabel("Delivery version").selectOption("artifact-studio-1");
  await expect(page.getByText("历史交付 · 只读")).toBeVisible();
  await page.getByLabel("Delivery version").selectOption("artifact-studio-2");
  await expect(page.locator(".finding-quote")).toHaveCount(0);
});

test("never converts stale, missing or file-only anchors into line rework", async ({ page }) => {
  await installStudio(page, "patch", undefined, "stale");
  await expect(page.getByText("当前 Diff 中未能定位此行")).toBeVisible();
  const panel = page.locator(".patch-observation");
  await expect(panel.getByRole("button", { name: /^定位 / })).toHaveCount(2);
  await panel.getByRole("button", { name: /新行/ }).click();
  await expect(page.locator('.finding-note[data-active="true"]')).toBeVisible();
  await expect(page.getByRole("button", { name: /^针对 / })).toHaveCount(0);
});
