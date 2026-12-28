import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, expect, it, vi } from "vitest";
import { ProjectsPage } from "./ProjectsPage";

const response = (body: unknown, ok = true) => Promise.resolve({ ok, status: ok ? 200 : 503, json: () => Promise.resolve(body) } as Response);
const version = (id: string, current = false) => ({ version_id: id, short_commit: id.slice(0, 12), commit: id, source_digest: `sha256:${id.padEnd(64, "a")}`, required_checks: ["unit", "browser"], max_checks: 12, authorization_scope: "review-projects registered", deployment: "workspace-demo", registered: true, current, iteration_ready: current, availability_reason: current ? "" : "请切换到当前可用版本" });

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
