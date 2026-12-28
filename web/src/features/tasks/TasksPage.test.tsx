import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TaskIndexData } from "../../api/contracts";
import { GatewayCommandError } from "../../api/workerCommands";
import { TasksPage } from "./TasksPage";

const taskCommandMocks = vi.hoisted(() => ({
  createTask: vi.fn(),
  newTaskIdempotencyKey: vi.fn(() => "web-task-fixed"),
  readTaskCreateOptions: vi.fn(),
}));

vi.mock("../../api/taskCommands", () => taskCommandMocks);

const data: TaskIndexData = {
  tasks: [
    {
      task_id: "task-running",
      title: "Running delivery",
      workspace: "workspace-a",
      status: "running",
      status_tone: "active",
      worker_session_id: "session-exact",
      updated_at: "2026-07-29T00:00:00Z",
    },
    {
      task_id: "task-completed",
      title: "Completed delivery",
      workspace: "workspace-a",
      status: "completed",
      status_tone: "success",
      updated_at: "2026-07-28T00:00:00Z",
    },
    {
      task_id: "task-failed",
      title: "Failed delivery",
      workspace: "workspace-b",
      status: "failed",
      status_tone: "danger",
      updated_at: "2026-07-27T00:00:00Z",
    },
  ],
  capacity: { used: 12, limit: 10 },
};

afterEach(() => {
  taskCommandMocks.createTask.mockReset();
  taskCommandMocks.newTaskIdempotencyKey.mockClear();
  taskCommandMocks.readTaskCreateOptions.mockReset();
});

const createOptions = {
  project_id: "project-local",
  workspace_id: "workspace-local",
  workspace_revision_id: "workspace-revision-local-v1",
  agent_profiles: [
    { id: "deepseek-codex-openai-v1", label: "Codex · DeepSeek" },
    { id: "kimi-codex-anthropic-v1", label: "Codex · Kimi" },
  ],
};

async function openCreateForm() {
  taskCommandMocks.readTaskCreateOptions.mockResolvedValue(createOptions);
  fireEvent.click(screen.getByRole("button", { name: "Create task" }));
  await waitFor(() => expect(screen.getByLabelText("Agent")).toBeEnabled());
}

describe("TasksPage", () => {
  it("requires confirmation and submits the exact iteration target and receipt", async () => {
    const target = {
      project_id: "project-local",
      workspace_revision_id: "git-abcdef0123456789abcdef0123456789abcdef01",
      source_digest: `sha256:${"a".repeat(64)}`,
    };
    taskCommandMocks.createTask.mockResolvedValue({
      command_id: "command-iteration", status: "accepted", view_ref: "/api/v1/views/task_summary/task-iteration",
    });
    taskCommandMocks.readTaskCreateOptions.mockResolvedValue({
      ...createOptions, workspace_revision_id: target.workspace_revision_id,
    });
    render(<TasksPage data={data} iterationTarget={target} onNavigate={vi.fn()} />);
    fireEvent.click(screen.getByRole("button", { name: "Create task" }));
    await screen.findByLabelText("Agent");
    const form = screen.getByRole("form", { name: "Create task" });
    expect(within(form).getByText(target.workspace_revision_id, { exact: true })).toBeVisible();
    expect(within(form).getByText(target.source_digest, { exact: true })).toBeVisible();
    expect(screen.getByRole("button", { name: /^Create$/ })).toBeDisabled();
    fireEvent.click(screen.getByLabelText("我确认按上述项目、Workspace、完整提交和源码摘要创建"));
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Iteration" } });
    fireEvent.change(screen.getByLabelText("Goal"), { target: { value: "Verify exact target" } });
    fireEvent.click(screen.getByRole("button", { name: /^Create$/ }));
    await waitFor(() => expect(taskCommandMocks.createTask).toHaveBeenCalledTimes(1));
    expect(taskCommandMocks.createTask.mock.calls[0][1].workspace).toEqual({
      project_id: target.project_id, workspace_id: createOptions.workspace_id,
      workspace_revision_id: target.workspace_revision_id, source_digest: target.source_digest,
    });
    expect(screen.getByRole("status")).toHaveTextContent("task-iteration");
  });

  it("opens an invalid iteration link as a blocked form without showing the default project", async () => {
    taskCommandMocks.readTaskCreateOptions.mockResolvedValue(createOptions);
    render(<TasksPage data={data} iterationTargetError="迭代目标参数缺失或已篡改" onNavigate={vi.fn()} />);
    expect(screen.getByRole("form", { name: "Create task" })).toBeVisible();
    expect(screen.getByRole("alert")).toHaveTextContent("迭代目标参数缺失或已篡改");
    expect(screen.queryByRole("group", { name: "Task creation context" })).toBeNull();
    expect(screen.getByRole("button", { name: /^Create$/ })).toBeDisabled();
  });

  it("invalidates a confirmed iteration target after target_unavailable", async () => {
    const target = {
      project_id: "project-local",
      workspace_revision_id: "git-abcdef0123456789abcdef0123456789abcdef01",
      source_digest: `sha256:${"a".repeat(64)}`,
    };
    taskCommandMocks.readTaskCreateOptions.mockResolvedValue({
      ...createOptions, workspace_revision_id: target.workspace_revision_id,
    });
    taskCommandMocks.createTask
      .mockRejectedValueOnce(new GatewayCommandError("target_unavailable"))
      .mockResolvedValueOnce({
        command_id: "command-reselected", status: "accepted",
        view_ref: "/api/v1/views/task_summary/task-reselected",
      });
    const { rerender } = render(<TasksPage data={data} iterationTarget={target} onNavigate={vi.fn()} />);
    await screen.findByLabelText("Agent");
    fireEvent.click(screen.getByLabelText("我确认按上述项目、Workspace、完整提交和源码摘要创建"));
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Stale iteration" } });
    fireEvent.change(screen.getByLabelText("Goal"), { target: { value: "Target changed" } });
    fireEvent.click(screen.getByRole("button", { name: /^Create$/ }));
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("项目权限或快照已变化，请返回项目页重新选择版本后再试。"));
    expect(screen.getByLabelText("我确认按上述项目、Workspace、完整提交和源码摘要创建")).toBeDisabled();
    expect(screen.getByRole("button", { name: /^Create$/ })).toBeDisabled();
    expect(screen.getByLabelText("Title")).toBeDisabled();

    const sameTargetNewObject = { ...target };
    rerender(<TasksPage data={data} mutationsEnabled={false} iterationTarget={sameTargetNewObject} onNavigate={vi.fn()} />);
    rerender(<TasksPage data={data} mutationsEnabled iterationTarget={{ ...sameTargetNewObject }} onNavigate={vi.fn()} />);
    expect(screen.getByLabelText("我确认按上述项目、Workspace、完整提交和源码摘要创建")).toBeDisabled();
    expect(screen.getByRole("button", { name: /^Create$/ })).toBeDisabled();
    fireEvent.click(screen.getByLabelText("我确认按上述项目、Workspace、完整提交和源码摘要创建"));
    fireEvent.click(screen.getByRole("button", { name: /^Create$/ }));
    expect(taskCommandMocks.createTask).toHaveBeenCalledTimes(1);

    const replacementTarget = { ...sameTargetNewObject, source_digest: `sha256:${"b".repeat(64)}` };
    rerender(<TasksPage data={data} mutationsEnabled iterationTarget={replacementTarget} onNavigate={vi.fn()} />);
    const confirmation = screen.getByLabelText("我确认按上述项目、Workspace、完整提交和源码摘要创建");
    await waitFor(() => expect(confirmation).toBeEnabled());
    fireEvent.click(confirmation);
    expect(screen.getByRole("button", { name: /^Create$/ })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: /^Create$/ }));
    await waitFor(() => expect(taskCommandMocks.createTask).toHaveBeenCalledTimes(2));
  });

  it("searches only loaded tasks and preserves the selected lifecycle filter", () => {
    const navigate = vi.fn();
    render(<TasksPage data={data} onNavigate={navigate} />);
    const search = screen.getByRole("searchbox", { name: "搜索任务" });
    fireEvent.change(search, { target: { value: " SESSION-Exact " } });
    expect(screen.getByText("Running delivery")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Completed" }));
    expect(screen.getByText("No tasks match this view.")).toBeVisible();
    fireEvent.change(search, { target: { value: "workspace-b" } });
    expect(screen.getByText("Failed delivery")).toBeVisible();
    expect(screen.queryByText("Completed delivery")).toBeNull();
    fireEvent.change(search, { target: { value: "task-completed" } });
    expect(screen.getByText("Completed delivery")).toBeVisible();
    fireEvent.change(search, { target: { value: "" } });
    expect(screen.getByText("Failed delivery")).toBeVisible();
    expect(screen.queryByText("Running delivery")).toBeNull();
    expect(navigate).not.toHaveBeenCalled();
  });

  it("filters active, completed, and all Tasks while preserving server status", () => {
    render(<TasksPage data={data} onNavigate={vi.fn()} />);

    expect(screen.getByText("Running delivery")).toBeInTheDocument();
    expect(screen.queryByText("Completed delivery")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Completed" }));
    expect(screen.getByText("Completed delivery")).toBeInTheDocument();
    expect(screen.getByText("Failed delivery")).toBeInTheDocument();
    expect(screen.queryByText("Running delivery")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "All" }));
    expect(screen.getByText("running")).toBeInTheDocument();
    expect(screen.getByText("completed")).toBeInTheDocument();
    expect(screen.getByText("failed")).toBeInTheDocument();
  });

  it("submits the existing direct TaskSpec command and reports accepted projection lag", async () => {
    taskCommandMocks.createTask.mockResolvedValue({ command_id: "command-1", status: "accepted" });
    render(<TasksPage data={data} onNavigate={vi.fn()} />);

    await openCreateForm();
    const context = screen.getByRole("group", { name: "Task creation context" });
    expect(within(context).getByText(createOptions.project_id)).toBeVisible();
    expect(within(context).getByText(createOptions.workspace_id)).toBeVisible();
    expect(within(context).getByText(createOptions.workspace_revision_id)).toBeVisible();
    expect(within(context).getByText("Codex · DeepSeek")).toBeVisible();
    expect(within(context).getByText("交付后由用户手动验收")).toBeVisible();
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "  Direct task  " } });
    fireEvent.change(screen.getByLabelText("Goal"), { target: { value: "  Preserve commands\n  go test ./...  " } });
    fireEvent.change(screen.getByLabelText("Agent"), { target: { value: "kimi-codex-anthropic-v1" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    await waitFor(() => expect(taskCommandMocks.createTask).toHaveBeenCalledWith(fetch, {
      idempotencyKey: "web-task-fixed",
      title: "Direct task",
      goal: "Preserve commands\n  go test ./...",
      agentProfileId: "kimi-codex-anthropic-v1",
      acceptanceMode: "manual",
      workspace: {
        project_id: createOptions.project_id,
        workspace_id: createOptions.workspace_id,
        workspace_revision_id: createOptions.workspace_revision_id,
      },
    }));
    expect(screen.getByRole("status")).toHaveTextContent(
      "Task accepted, but the receipt did not include a trusted task ID. Waiting without choosing a target.",
    );
  });

  it.each(["cancelled", "running"])("tracks the receipt through projection lag, filtering, queued and %s", async status => {
    const createdTaskId = `task-${"a1234567".repeat(4)}`;
    taskCommandMocks.createTask.mockResolvedValue({
      command_id: "command-created", status: "accepted",
      view_ref: `/api/v1/views/task_summary/${createdTaskId}`,
    });
    const onNavigate = vi.fn();
    const { rerender } = render(<TasksPage data={data} onNavigate={onNavigate} />);

    await openCreateForm();
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Running delivery" } });
    fireEvent.change(screen.getByLabelText("Goal"), { target: { value: "Track only the receipt target" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    const result = await screen.findByRole("status", { name: "Task creation status" });
    expect(within(result).getByText(createdTaskId, { exact: true })).toBeVisible();
    expect(result).toHaveTextContent("等待任务投影同步");
    expect(screen.queryByRole("button", { name: /打开工作台/ })).not.toBeInTheDocument();
    expect(onNavigate).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "Completed" }));
    fireEvent.change(screen.getByRole("searchbox", { name: "搜索任务" }), {
      target: { value: "another task" },
    });
    const projected = {
      task_id: createdTaskId, title: "Running delivery", workspace: "workspace-local",
      status: "queued", status_tone: "waiting" as const, updated_at: "2026-12-26T00:00:00Z",
    };
    rerender(<TasksPage data={{ ...data, tasks: [...data.tasks, projected] }} onNavigate={onNavigate} />);
    expect(screen.getByText("No tasks match this view.")).toBeVisible();
    expect(within(result).getByText("queued")).toBeVisible();
    expect(result).toHaveTextContent("等待分配 Worker");

    if (status === "cancelled") {
      rerender(<TasksPage data={{ ...data, tasks: [...data.tasks, { ...projected, status }] }} onNavigate={onNavigate} />);
      expect(result).toHaveTextContent("cancelled");
      expect(result).not.toHaveTextContent("等待分配 Worker");
      expect(screen.queryByRole("button", { name: /打开工作台/ })).toBeNull();
      return;
    }

    rerender(<TasksPage data={{ ...data, tasks: [
      ...data.tasks,
      { ...projected, status: "running", status_tone: "active" as const,
        worker_session_id: "session-created-exact" },
      { ...projected, task_id: "task-same-name", worker_session_id: "session-wrong" },
    ] }} onNavigate={onNavigate} />);
    expect(result).toHaveTextContent("running");
    expect(within(result).getByText(createdTaskId, { exact: true })).toBeVisible();
    const openWorkbench = screen.getByRole("button", { name: /打开工作台/ });
    expect(result).not.toContainElement(openWorkbench);
    expect(onNavigate).not.toHaveBeenCalled();

    rerender(<TasksPage data={{ ...data, tasks: [
      ...data.tasks,
      { ...projected, status: "delivered", status_tone: "success" as const,
        worker_session_id: "session-created-exact" },
    ] }} onNavigate={onNavigate} />);
    expect(result).toHaveTextContent("delivered");
    expect(within(result).getByText(createdTaskId, { exact: true })).toBeVisible();
    fireEvent.click(openWorkbench);
    expect(onNavigate).toHaveBeenCalledWith("/workers/session-created-exact");
    expect(onNavigate).not.toHaveBeenCalledWith("/workers/session-wrong");
  });

  it.each([
    undefined,
    "/api/v1/views/task_summary/",
    "/api/v1/views/task_summary/not-a-task",
    "/api/v1/views/task_summary/task-created/extra",
    "/api/v1/views/worker_detail/task-created",
  ])("does not guess a task target from an untrusted receipt %s", async (viewRef) => {
    taskCommandMocks.createTask.mockResolvedValue({
      command_id: "command-untrusted", status: "accepted", view_ref: viewRef,
    });
    const onNavigate = vi.fn();
    render(<TasksPage data={data} onNavigate={onNavigate} />);

    await openCreateForm();
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Running delivery" } });
    fireEvent.change(screen.getByLabelText("Goal"), { target: { value: "Do not infer by title" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    await waitFor(() => expect(taskCommandMocks.createTask).toHaveBeenCalledTimes(1));
    expect(screen.getByRole("status", { name: "Task creation status" }))
      .toHaveTextContent("did not include a trusted task ID");
    expect(screen.queryByText("task-running", { selector: ".task-create-result code" })).not.toBeInTheDocument();
    expect(onNavigate).not.toHaveBeenCalled();
  });

  it("routes Assistant through the explicit start page and only exact Workers through Worker links", () => {
    const onNavigate = vi.fn();
    render(<TasksPage data={data} onNavigate={onNavigate} />);

    fireEvent.click(screen.getByRole("button", { name: "Start Assistant conversation" }));
    expect(onNavigate).toHaveBeenLastCalledWith("/assistant");

    fireEvent.click(screen.getByRole("button", {
      name: "Open Worker session-exact for Running delivery",
    }));
    expect(onNavigate).toHaveBeenLastCalledWith("/workers/session-exact");
    fireEvent.click(screen.getByRole("button", { name: "All" }));
    const completedRow = screen.getByRole("row", { name: /Completed delivery/ });
    expect(within(completedRow).queryByRole("button", { name: /Open Worker/ })).not.toBeInTheDocument();
  });

  it("uses native table headers and keeps the exact Worker action inside its cell", () => {
    render(<TasksPage data={data} onNavigate={vi.fn()} />);

    const table = screen.getByRole("table", { name: "Tasks" });
    expect(table.tagName).toBe("TABLE");
    expect(within(table).getAllByRole("columnheader").map((header) => header.textContent))
      .toEqual(["Task", "Status", "Workspace", "Updated", "Worker"]);
    const row = within(table).getByRole("row", { name: /Running delivery/ });
    expect(row.tagName).toBe("TR");
    expect(within(row).getAllByRole("cell")).toHaveLength(5);
    expect(within(row).getByRole("button", {
      name: "Open Worker session-exact for Running delivery",
    })).toBeVisible();
    expect(table.parentElement).toHaveClass("task-table-scroll");
  });

  it("shows authoritative over-capacity values without masking the excess", () => {
    render(<TasksPage data={data} onNavigate={vi.fn()} />);

    expect(screen.getByText("12")).toBeInTheDocument();
    expect(screen.getByText("of 10 sessions")).toBeInTheDocument();
    expect(screen.getByText("120% · 2 over capacity")).toBeInTheDocument();
  });

  it("suspends direct Task creation while projection authority is unavailable", async () => {
    const { rerender } = render(
      <TasksPage data={data} mutationsEnabled onNavigate={vi.fn()} />,
    );

    const createTask = screen.getByRole("button", { name: "Create task" });
    await openCreateForm();
    expect(screen.getByLabelText("Title")).toBeEnabled();

    rerender(<TasksPage data={data} mutationsEnabled={false} onNavigate={vi.fn()} />);
    expect(createTask).toBeDisabled();
    expect(screen.getByLabelText("Title")).toBeDisabled();
    expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();
    expect(screen.getByText("Task creation is suspended until the projection is live.")).toBeVisible();
  });

  it("revalidates current projection authority at the direct Task command boundary", async () => {
    const isMutationAuthorized = vi.fn().mockReturnValue(false);
    render(
      <TasksPage
        data={data}
        isMutationAuthorized={isMutationAuthorized}
        mutationsEnabled
        onNavigate={vi.fn()}
      />,
    );

    await openCreateForm();
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Do not submit" } });
    fireEvent.change(screen.getByLabelText("Goal"), { target: { value: "Authority changed" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    expect(isMutationAuthorized).toHaveBeenCalledTimes(1);
    expect(taskCommandMocks.createTask).not.toHaveBeenCalled();
    expect(screen.getByRole("status")).toHaveTextContent(
      "Task creation is suspended until the projection is live.",
    );
  });

  it("replaces an earlier accepted task with a definitive failure from the next submission", async () => {
    const taskA = "task-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    taskCommandMocks.newTaskIdempotencyKey
      .mockReturnValueOnce("web-task-a")
      .mockReturnValueOnce("web-task-b")
      .mockReturnValueOnce("web-task-b-revised");
    taskCommandMocks.createTask
      .mockResolvedValueOnce({ command_id: "command-a", status: "accepted",
        view_ref: `/api/v1/views/task_summary/${taskA}` })
      .mockRejectedValueOnce(new GatewayCommandError("invalid_request"))
      .mockResolvedValueOnce({ command_id: "command-b-revised", status: "accepted",
        view_ref: "/api/v1/views/task_summary/task-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" });
    const onNavigate = vi.fn();
    const { rerender } = render(<TasksPage data={data} onNavigate={onNavigate} />);
    await openCreateForm();

    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Task A" } });
    fireEvent.change(screen.getByLabelText("Goal"), { target: { value: "Create the first task" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));
    await screen.findByText(taskA, { exact: true });
    rerender(<TasksPage data={{ ...data, tasks: [...data.tasks, {
      task_id: taskA, title: "Task A", workspace: "workspace-local", status: "running",
      status_tone: "active", worker_session_id: "session-a", updated_at: "2026-12-26T01:00:00Z",
    }] }} onNavigate={onNavigate} />);
    expect(screen.getByRole("button", { name: /打开工作台/ })).toBeVisible();

    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Task B" } });
    fireEvent.change(screen.getByLabelText("Goal"), { target: { value: "Reject this request clearly" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    const status = screen.getByRole("status", { name: "Task creation status" });
    await waitFor(() => expect(status).toHaveTextContent("The command could not be validated."));
    expect(within(status).queryByText(taskA, { exact: true })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /打开工作台/ })).not.toBeInTheDocument();
    expect(screen.getByLabelText("Title")).toBeEnabled();
    expect(screen.getByLabelText("Title")).toHaveValue("Task B");
    expect(screen.getByLabelText("Goal")).toHaveValue("Reject this request clearly");
    expect(onNavigate).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Task B revised" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));
    await waitFor(() => expect(taskCommandMocks.createTask).toHaveBeenCalledTimes(3));
    expect(taskCommandMocks.createTask.mock.calls.map((call) => call[1].idempotencyKey))
      .toEqual(["web-task-a", "web-task-b", "web-task-b-revised"]);
    expect(taskCommandMocks.createTask.mock.calls[2][1].title).toBe("Task B revised");
  });

  it("holds the second request unchanged after response loss and tracks only it after a safe retry", async () => {
    const taskA = "task-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    const taskB = "task-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";
    taskCommandMocks.newTaskIdempotencyKey
      .mockReturnValueOnce("web-task-a")
      .mockReturnValueOnce("web-task-b");
    taskCommandMocks.createTask
      .mockResolvedValueOnce({ command_id: "command-a", status: "accepted",
        view_ref: `/api/v1/views/task_summary/${taskA}` })
      .mockRejectedValueOnce(new GatewayCommandError("network_error"))
      .mockResolvedValueOnce({ command_id: "command-b", status: "accepted",
        view_ref: `/api/v1/views/task_summary/${taskB}` });
    const onNavigate = vi.fn();
    const taskAProjection = {
      task_id: taskA, title: "Task A", workspace: "workspace-local", status: "running",
      status_tone: "active" as const, worker_session_id: "session-a", updated_at: "2026-12-26T01:00:00Z",
    };
    const { rerender } = render(<TasksPage data={data} onNavigate={onNavigate} />);
    await openCreateForm();

    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Task A" } });
    fireEvent.change(screen.getByLabelText("Goal"), { target: { value: "Create the first task" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));
    await screen.findByText(taskA, { exact: true });
    rerender(<TasksPage data={{ ...data, tasks: [...data.tasks, taskAProjection] }} onNavigate={onNavigate} />);
    expect(screen.getByRole("button", { name: /打开工作台/ })).toBeVisible();

    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Task B" } });
    fireEvent.change(screen.getByLabelText("Goal"), { target: { value: "Safely retry this exact request" } });
    fireEvent.change(screen.getByLabelText("Agent"), { target: { value: "kimi-codex-anthropic-v1" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    const retry = await screen.findByRole("button", { name: "Retry creation" });
    const status = screen.getByRole("status", { name: "Task creation status" });
    expect(status).toHaveTextContent(
      "Creation could not be confirmed. Retry the same request to avoid creating a duplicate.",
    );
    expect(within(status).queryByText(taskA, { exact: true })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /打开工作台/ })).not.toBeInTheDocument();
    expect(screen.getByLabelText("Title")).toBeDisabled();
    expect(screen.getByLabelText("Title")).toHaveValue("Task B");
    expect(screen.getByLabelText("Goal")).toBeDisabled();
    expect(screen.getByLabelText("Agent")).toBeDisabled();
    expect(taskCommandMocks.createTask).toHaveBeenCalledTimes(2);

    const secondRequest = taskCommandMocks.createTask.mock.calls[1][1];
    fireEvent.click(retry);
    await waitFor(() => expect(taskCommandMocks.createTask).toHaveBeenCalledTimes(3));
    expect(taskCommandMocks.createTask.mock.calls[2][1]).toBe(secondRequest);
    expect(secondRequest).toMatchObject({
      idempotencyKey: "web-task-b", title: "Task B", goal: "Safely retry this exact request",
      agentProfileId: "kimi-codex-anthropic-v1",
    });
    expect(taskCommandMocks.newTaskIdempotencyKey).toHaveBeenCalledTimes(2);
    expect(within(status).getByText(taskB, { exact: true })).toBeVisible();

    rerender(<TasksPage data={{ ...data, tasks: [...data.tasks, taskAProjection, {
      task_id: taskB, title: "Task B", workspace: "workspace-local", status: "running",
      status_tone: "active", worker_session_id: "session-b", updated_at: "2026-12-26T02:00:00Z",
    }] }} onNavigate={onNavigate} />);
    fireEvent.click(screen.getByRole("button", { name: /打开工作台/ }));
    expect(onNavigate).toHaveBeenCalledWith("/workers/session-b");
    expect(onNavigate).not.toHaveBeenCalledWith("/workers/session-a");
  });

  it("shows the allowed YHC option and retries uncertain creation with the original payload", async () => {
    taskCommandMocks.readTaskCreateOptions.mockResolvedValue({
      ...createOptions,
      agent_profiles: [{ id: "deepseek-yhc-first-report-v1", label: "YHC · DeepSeek (isolated)" }],
    });
    taskCommandMocks.createTask.mockRejectedValueOnce(new Error("response lost")).mockResolvedValueOnce({});
    render(<TasksPage data={data} onNavigate={vi.fn()} />);
    fireEvent.click(screen.getByRole("button", { name: "Create task" }));
    await screen.findByRole("option", { name: "YHC · DeepSeek (isolated)" });
    expect(screen.queryByRole("option", { name: "Codex · Kimi" })).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Review report" } });
    fireEvent.change(screen.getByLabelText("Goal"), { target: { value: "Verify the results" } });
    fireEvent.click(screen.getByRole("button", { name: /^Create$/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Retry creation" }));
    await waitFor(() => expect(taskCommandMocks.createTask).toHaveBeenCalledTimes(2));
    expect(taskCommandMocks.createTask.mock.calls[0][1]).toBe(taskCommandMocks.createTask.mock.calls[1][1]);
    expect(taskCommandMocks.createTask.mock.calls[0][1].agentProfileId).toBe("deepseek-yhc-first-report-v1");
    expect(taskCommandMocks.newTaskIdempotencyKey).toHaveBeenCalledTimes(1);
  });
});
