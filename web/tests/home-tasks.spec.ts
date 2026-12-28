import { expect, test } from "@playwright/test";
import type { HomeDashboardData } from "../src/api/homeContracts";
import { demoHomeDashboard, homeSnapshot, installFrontierEventHarness, mockFrontier } from "./frontierMock";

test("the Task form preserves the server revision and a multiline Goal across viewport changes", async ({ page }) => {
  await installFrontierEventHarness(page);
  await mockFrontier(page);
  const revision = "git-" + "abcdef01".repeat(8);
  const taskId = "task-" + "a1234567".repeat(4);
  await page.route("**/api/v1/tasks", (route) => route.fulfill({ status: 202, json: {
    command_id: "create-1", status: "accepted", view_ref: "/api/v1/views/task_summary/" + taskId,
  } }));
  await page.route("**/api/v1/tasks/create-options", (route) => route.fulfill({ json: {
    project_id: "project-local", workspace_id: "workspace-local", workspace_revision_id: revision,
    agent_profiles: [{ id: "deepseek-codex-openai-v1", label: "Codex · DeepSeek" }],
  } }));
  await page.goto("/tasks");
  await page.getByRole("button", { name: "Create task" }).click();
  const form = page.getByRole("form", { name: "Create task" });
  const goal = '只读核验，逐项列出结果。\n\n```sh\n  rc=0\n  make test || rc=$?\n  exit "$rc"\n```';
  const field = form.getByRole("textbox", { name: "Goal" });
  await field.fill(goal);
  for (const width of [1440, 1080, 1024, 390]) {
    await page.setViewportSize({ width, height: 844 });
    await expect(field).toHaveValue(goal);
    await expect(form.getByText(revision, { exact: true })).toBeVisible();
    expect(await form.evaluate((el) => el.scrollWidth <= el.clientWidth &&
      el.getBoundingClientRect().right <= document.documentElement.clientWidth + 1)).toBe(true);
  }
  await form.getByLabel("Title").fill("Check the submitted revision");
  await expect(form.getByRole("combobox", { name: "Agent" })).toHaveValue("deepseek-codex-openai-v1");
  const request = page.waitForRequest((req) => req.method() === "POST" && new URL(req.url()).pathname === "/api/v1/tasks");
  await form.getByRole("button", { name: "Create", exact: true }).click();
  expect((await request).postDataJSON()).toMatchObject({
    goal, workspace_revision_id: revision, target: { ref: revision },
    agent_profile_id: "deepseek-codex-openai-v1", acceptance_mode: "manual",
  });
  await expect(form.getByRole("status").getByText(taskId, { exact: true })).toBeVisible();
  expect(await form.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
});

test("Home renders authoritative states and canonical deep links", async ({ page }) => {
  await mockFrontier(page);
  await page.goto("/");

  await expect(page.getByRole("heading", { name: "Needs your attention" })).toBeVisible();
  const attention = page.getByRole("region", { name: "Needs your attention" });
  const workers = page.getByRole("region", { name: "Recent Worker sessions" });
  await expect(attention.getByRole("link", { name: /Confirm the Home dashboard contract/ }))
    .toHaveAttribute("href", "/workers/worker-home-idle");
  await expect(workers.getByRole("link", { name: /worker-home-idle/ }))
    .toHaveAttribute("href", "/workers/worker-home-idle");
  await expect(page.getByRole("link", { name: "report artifact-home-report" }))
    .toHaveAttribute("href", "/artifacts/artifact-home-report");
  await expect(page.getByText(/manual acceptance/)).toBeVisible();
  await expect(page.getByRole("link", { name: "Start Assistant conversation" }))
    .toHaveAttribute("href", "/assistant");
  await expect(page.getByRole("link", { name: "View all tasks" }))
    .toHaveAttribute("href", "/tasks");

  await page.getByRole("link", { name: "report artifact-home-report" }).click();
  await expect(page).toHaveURL(/\/artifacts\/artifact-home-report$/);
});

test("Home exposes loading, empty, and retryable error DOM without sample records", async ({ page }) => {
  await mockFrontier(page);
  let release!: () => void;
  const delayed = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/api/v1/views/home_dashboard/index", async (route) => {
    await delayed;
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(homeSnapshot(emptyHome())),
    });
  });

  await page.goto("/");
  await expect(page.getByRole("status", { name: "Loading Home dashboard" })).toHaveAttribute("aria-busy", "true");
  release();
  await expect(page.getByText("No tasks need your attention.")).toBeVisible();
  await expect(page.getByText("No recent Worker sessions.")).toBeVisible();
  await expect(page.getByText("No recent deliveries.")).toBeVisible();
  await expect(page.getByText("Confirm the Home dashboard contract")).toHaveCount(0);

  let attempts = 0;
  let available = false;
  await page.unroute("**/api/v1/views/home_dashboard/index");
  await page.route("**/api/v1/views/home_dashboard/index", async (route) => {
    attempts += 1;
    // Development can mount twice. Keep the endpoint down until the user retries.
    if (!available) {
      await route.fulfill({ status: 503, contentType: "text/plain", body: "unavailable" });
      return;
    }
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(homeSnapshot()),
    });
  });
  await page.reload();
  await expect(page.getByRole("alert"))
    .toContainText("Frontier snapshot is temporarily unavailable.");
  const initialAttempts = attempts;
  expect([1, 2]).toContain(initialAttempts);
  available = true;
  await page.getByRole("button", { name: "Retry Home dashboard" }).click();
  await expect(page.getByRole("heading", { name: "Needs your attention" })).toBeVisible();
  expect(attempts).toBe(initialAttempts + 1);
});

test("Home and Tasks remain responsive and keep their single authoritative View identities", async ({ page }) => {
  const views: string[] = [];
  page.on("request", (request) => {
    const match = new URL(request.url()).pathname.match(/^\/api\/v1\/views\/([^/]+)\/([^/]+)$/);
    if (match) views.push(`${match[1]}/${match[2]}`);
  });
  await mockFrontier(page);

  for (const [path, expectedView] of [["/", "home_dashboard/index"], ["/tasks", "task_summary/index"]] as const) {
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: width === 390 ? 844 : 1000 });
      await page.goto(path);
      await expect(page.locator("body")).toBeVisible();
      expect(await page.evaluate(() => document.body.scrollWidth <= document.documentElement.clientWidth + 1)).toBe(true);
    }
    expect(views.filter((view) => view === expectedView).length).toBeGreaterThan(0);
  }

  expect(views).toContain("home_dashboard/index");
  expect(views).toContain("task_summary/index");
});

function emptyHome(): HomeDashboardData {
  return {
    ...demoHomeDashboard,
    attention_tasks: [],
    recent_workers: [],
    recent_deliveries: [],
    capacity: { used: 0, limit: 10 },
  };
}
