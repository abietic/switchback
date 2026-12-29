import { expect, test } from "@playwright/test";
import { createServer } from "node:http";
import type { Socket } from "node:net";
import { snapshotFor } from "./frontierMock";

test("1440 项目路径可搜索、切版本并阻止过期目标建单", async ({ page }) => {
  const sse = await openLocalTaskSSE();
  try {
  await page.route("**/api/v1/projects", (route) => route.fulfill({ json: { projects: [{ project_id: "project-29", name: "Project 29", versions: 2 }] } }));
  await page.route("**/api/v1/projects/project-29/versions/**", (route) => route.fulfill({ json: { project_id: "project-29", name: "Project 29", registered: true, versions: [{ version_id: "abcdef0123456789abcdef0123456789abcdef01", short_commit: "abcdef012345", commit: "abcdef0123456789abcdef0123456789abcdef01", source_digest: "sha256:" + "a".repeat(64), required_checks: ["unit", "browser"], max_checks: 12, authorization_scope: "review-projects registered", deployment: "workspace-demo", registered: true, current: true, iteration_ready: true, snapshot_configured: true }, { version_id: "1111111111112222222222223333333333334444", short_commit: "111111111111", commit: "1111111111112222222222223333333333334444", source_digest: "sha256:" + "b".repeat(64), required_checks: ["unit"], max_checks: 8, authorization_scope: "review-projects registered", deployment: "workspace-old", registered: true, current: false, iteration_ready: false, snapshot_configured: true, availability_reason: "已配置但失效：部署映射不一致" }, { version_id: "2222222222223333333333334444444444445555", short_commit: "222222222222", commit: "2222222222223333333333334444444444445555", source_digest: "sha256:" + "c".repeat(64), required_checks: ["unit"], max_checks: 8, authorization_scope: "review-projects registered", deployment: "workspace-demo", registered: true, current: false, iteration_ready: true, snapshot_configured: true, availability_reason: "" }], tasks: [] } }));
  await page.route("**/api/v1/views/task_summary/index", (route) => route.fulfill({ json: snapshotFor("task_summary", "index") }));
  await page.route("**/api/v1/views/task_summary/index/events**", (route) => {
    const requestURL = new URL(route.request().url());
    return route.continue({ url: `${sse.url}${requestURL.search}` });
  });
  await page.route("**/api/v1/tasks/create-options", (route) => route.fulfill({ json: {
    project_id: "project-29", workspace_id: "workspace-local",
    workspace_revision_id: "git-abcdef0123456789abcdef0123456789abcdef01",
    agent_profiles: [{ id: "deepseek-codex-openai-v1", label: "Codex · DeepSeek" }],
  } }));
  await page.route("**/api/v1/tasks", (route) => route.fulfill({ status: 202, json: {
    command_id: "command-project-iteration", status: "accepted",
    view_ref: "/api/v1/views/task_summary/task-project-iteration",
  } }));
  await page.goto("/projects?project=project-29&version=abcdef0123456789abcdef0123456789abcdef01");
  await expect(page.locator(".project-status-strip strong")).toHaveText("当前可迭代");
  await page.getByRole("button", { name: "发起迭代" }).click();
  await expect(page).toHaveURL(/\/tasks\?project=project-29&version=.*&digest=sha256/);
  const form = page.getByRole("form", { name: "Create task" });
  await expect(form).toBeVisible();
  await expect(form.getByLabel("Title")).toBeEnabled();
  await expect(form.getByText("git-abcdef0123456789abcdef0123456789abcdef01", { exact: true })).toBeVisible();
  await form.getByLabel("我确认按上述项目、Workspace、完整提交和源码摘要创建").check();
  await form.getByLabel("Title").fill("Project iteration");
  await form.getByLabel("Goal").fill("Review exact target");
  const request = page.waitForRequest((req) => req.method() === "POST" && new URL(req.url()).pathname === "/api/v1/tasks");
  await form.getByRole("button", { name: /^Create$/ }).click();
  expect((await request).postDataJSON()).toMatchObject({
    project_id: "project-29", workspace_revision_id: "git-abcdef0123456789abcdef0123456789abcdef01",
    target: { ref: "git-abcdef0123456789abcdef0123456789abcdef01" },
  });
  await expect(form.getByRole("status")).toContainText("task-project-iteration");
  expect(sse.requests).toContain("?cursor=1%3A1");
  await page.goBack();
  await expect(page.getByLabel("切换版本")).toHaveValue("abcdef0123456789abcdef0123456789abcdef01");
  await page.getByLabel("切换版本").selectOption("1111111111112222222222223333333333334444");
  await expect(page.getByRole("button", { name: "发起迭代" })).toBeDisabled();
  await expect(page.getByLabel("切换版本")).toContainText("111111111111 · 仅登记");
  await page.getByLabel("切换版本").selectOption("2222222222223333333333334444444444445555");
  await expect(page.getByRole("button", { name: "发起迭代" })).toBeEnabled();
  await expect(page.getByLabel("切换版本")).toContainText("222222222222 · 可迭代");
  await page.reload();
  await expect(page.locator("main.projects-page h2")).toHaveText("项目");
  await expect(page.getByLabel("切换版本")).toHaveValue("2222222222223333333333334444444444445555");
  await expect(page.getByRole("button", { name: "发起迭代" })).toBeEnabled();
  } finally {
    await sse.close();
  }
});

async function openLocalTaskSSE() {
  const requests: string[] = [];
  const sockets = new Set<Socket>();
  const server = createServer((request, response) => {
    const requestURL = new URL(request.url ?? "/", "http://127.0.0.1");
    if (requestURL.pathname !== "/api/v1/views/task_summary/index/events" || !requestURL.searchParams.has("cursor")) {
      response.writeHead(404);
      response.end();
      return;
    }
    requests.push(requestURL.search);
    response.writeHead(200, {
      "Access-Control-Allow-Origin": "*",
      "Cache-Control": "no-cache",
      "Connection": "keep-alive",
      "Content-Type": "text/event-stream",
    });
    response.write(": connected\n\n");
  });
  server.on("connection", (socket) => {
    sockets.add(socket);
    socket.once("close", () => sockets.delete(socket));
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("local SSE server did not bind a port");
  return {
    url: `http://127.0.0.1:${address.port}/api/v1/views/task_summary/index/events`,
    requests,
    close: async () => {
      for (const socket of sockets) socket.destroy();
      await new Promise<void>((resolve) => server.close(() => resolve()));
    },
  };
}
