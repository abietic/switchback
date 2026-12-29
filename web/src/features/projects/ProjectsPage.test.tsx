import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, expect, it, vi } from "vitest";
import { ProjectsPage } from "./ProjectsPage";

const response = (body: unknown, ok = true) => Promise.resolve({ ok, status: ok ? 200 : 503, json: () => Promise.resolve(body) } as Response);
const version = (id: string, current = false) => ({ version_id: id, short_commit: id.slice(0, 12), commit: id, source_digest: `sha256:${id.padEnd(64, "a")}`, required_checks: ["unit", "browser"], max_checks: 12, authorization_scope: "review-projects registered", deployment: "workspace-demo", registered: true, current, iteration_ready: current, snapshot_configured: current, availability_reason: current ? "" : "请切换到当前可用版本" });

afterEach(() => vi.restoreAllMocks());

it("搜索并保留项目/版本选择，明确禁用非当前版本迭代", async () => {
  const projects = Array.from({ length: 30 }, (_, index) => ({ project_id: `project-${index}`, name: `Project ${index}`, versions: 2 }));
  const current = "abcdef0123456789abcdef0123456789abcdef01";
  vi.stubGlobal("fetch", vi.fn((url: string) => url === "/api/v1/projects" ? response({ projects }) : response({ project_id: "project-29", name: "Project 29", registered: true, versions: [version(current, true), version("1111111111112222222222223333333333334444")], tasks: [] })));
  render(<MemoryRouter initialEntries={["/projects?project=project-29&version=abcdef0123456789abcdef0123456789abcdef01"]}><ProjectsPage onNavigate={vi.fn()} /></MemoryRouter>);
  await screen.findByRole("button", { name: /^Project 29project-29/ });
  expect(screen.getByText("当前可迭代", { selector: "strong", exact: true })).toBeVisible();
  fireEvent.change(screen.getByLabelText("切换版本"), { target: { value: "1111111111112222222222223333333333334444" } });
  await waitFor(() => expect(screen.getByRole("button", { name: "发起迭代" })).toBeDisabled());
});

it("目录不可用时给出下一步且不假装有项目记录", async () => {
  vi.stubGlobal("fetch", vi.fn(() => response({}, false)));
  render(<MemoryRouter><ProjectsPage onNavigate={vi.fn()} /></MemoryRouter>);
  expect(await screen.findByRole("alert")).toHaveTextContent("现有建单仍可用");
});

it("显示已配置的非当前版本可迭代，并保留仅登记原因", async () => {
  const current = "abcdef0123456789abcdef0123456789abcdef01";
  const old = "1111111111112222222222223333333333334444";
  vi.stubGlobal("fetch", vi.fn((url: string) => url === "/api/v1/projects"
    ? response({ projects: [{ project_id: "project-a", name: "Project A", versions: 2 }] })
    : response({ project_id: "project-a", name: "Project A", registered: true, versions: [
      { ...version(current, true), snapshot_configured: true },
      { ...version(old), iteration_ready: true, snapshot_configured: true },
    ], tasks: [] })));
  const onNavigate = vi.fn();
  render(<MemoryRouter initialEntries={["/projects?project=project-a&version=" + old]}><ProjectsPage onNavigate={onNavigate} /></MemoryRouter>);
  await screen.findByRole("button", { name: /^Project Aproject-a/ });
  expect(screen.getByText("可迭代", { selector: "strong", exact: true })).toBeVisible();
  expect(screen.getByRole("button", { name: "发起迭代" })).toBeEnabled();
});

it("下拉标签与详情一致区分当前不可执行、非当前可执行和仅登记", async () => {
  const current = "abcdef0123456789abcdef0123456789abcdef01";
  const ready = "1111111111112222222222223333333333334444";
  const registered = "2222222222223333333333334444444444445555";
  vi.stubGlobal("fetch", vi.fn((url: string) => url === "/api/v1/projects"
    ? response({ projects: [{ project_id: "project-a", name: "Project A", versions: 3 }] })
    : response({ project_id: "project-a", name: "Project A", registered: true, versions: [
      { ...version(current, true), iteration_ready: false, snapshot_configured: true, availability_reason: "已配置但失效：部署映射不一致" },
      { ...version(ready), iteration_ready: true, snapshot_configured: true, availability_reason: "" },
      { ...version(registered), iteration_ready: false, snapshot_configured: false, availability_reason: "未启用：运维未配置可执行的本地只读快照" },
    ], tasks: [] })));
  render(<MemoryRouter initialEntries={["/projects?project=project-a&version=" + current]}><ProjectsPage onNavigate={vi.fn()} /></MemoryRouter>);
  await screen.findByRole("button", { name: /^Project Aproject-a/ });
  expect(screen.getByRole("option", { name: /abcdef012345 · 仅登记/ })).toBeVisible();
  expect(screen.getByRole("option", { name: /111111111111 · 可迭代/ })).toBeVisible();
  fireEvent.change(screen.getByLabelText("切换版本"), { target: { value: ready } });
  await waitFor(() => expect(screen.getByText("可迭代", { selector: "strong", exact: true })).toBeVisible());
  fireEvent.change(screen.getByLabelText("切换版本"), { target: { value: registered } });
  await waitFor(() => expect(screen.getByText("仅登记", { selector: "strong", exact: true })).toBeVisible());
  expect(screen.getByRole("button", { name: "发起迭代" })).toBeDisabled();
});
