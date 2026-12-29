import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ComponentProps } from "react";
import { MemoryRouter } from "react-router";
import { describe, expect, it, vi } from "vitest";
import type { ApprovalRequest, TransientDisplayDelta, WorkerDetailData } from "../../api/contracts";
import { GatewayCommandError } from "../../api/workerCommands";
import { demoWorker } from "../../demo/data";
import { ThemeProvider } from "../../providers/ThemeProvider";
import { WorkerDetailPage } from "./WorkerDetailPage";
import { taskDecisionScopeKeyFor } from "./useWorkerCommandAuthority";

function worker(overrides: Partial<WorkerDetailData> = {}): WorkerDetailData {
  return { ...demoWorker, ...overrides };
}

function deferred<T>() {
  let resolve!: (value: T | PromiseLike<T>) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((resolvePromise, rejectPromise) => {
    resolve = resolvePromise;
    reject = rejectPromise;
  });
  return { promise, reject, resolve };
}

function renderWorker(props: ComponentProps<typeof WorkerDetailPage>) {
  return render(
    <ThemeProvider>
      <WorkerDetailPage {...props} />
    </ThemeProvider>,
    { wrapper: MemoryRouter },
  );
}

describe("WorkerDetail", () => {
  it("explains Worker loss and confirms exact cancellation before a retry with the same intent", async () => {
    const onTaskCommand = vi.fn()
      .mockRejectedValueOnce(new GatewayCommandError("network_error"))
      .mockResolvedValueOnce({ command_id: "command-cancel", status: "accepted" });
    renderWorker({
      worker: worker({ status: "lost", task_status: "waiting_user", run_status: "failed", turn_status: "failed", artifacts: [] }),
      availableActions: [{ action: "task.cancel", target_id: "task-switchback-counter", expected_revision: 8 }],
      onTaskCommand, transient: [],
    });
    expect(screen.getByRole("alert", { name: "Worker 运行中断" })).toHaveTextContent("不会自动重试");
    fireEvent.click(screen.getByRole("button", { name: "取消任务" }));
    expect(onTaskCommand).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "确认取消任务" }));
    expect(onTaskCommand).toHaveBeenCalledWith(expect.objectContaining({
      taskId: "task-switchback-counter", expectedTaskRevision: 8, action: "cancel",
    }));
    const retry = await screen.findByRole("button", { name: "Retry Task decision" });
    await waitFor(() => expect(retry).toBeEnabled());
    fireEvent.click(retry);
    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledTimes(2));
    expect(onTaskCommand.mock.calls[1][0]).toEqual(onTaskCommand.mock.calls[0][0]);
  });

  it("keeps the previous report read-only and cancels only the interrupted rework Task", async () => {
    const onTaskCommand = vi.fn().mockResolvedValue({ command_id: "cancel-rework", status: "accepted" });
    renderWorker({
      worker: worker({ status: "lost", task_status: "waiting_user", run_status: "failed", turn_status: "failed",
        active_worker_run_id: "run-rework", active_agent_turn_id: "turn-rework" }),
      availableActions: [{ action: "task.cancel", target_id: "task-switchback-counter", expected_revision: 8 }],
      onTaskCommand, transient: [],
    });
    await screen.findByText("历史交付 · 只读");
    expect(screen.queryByRole("button", {name:"Accept"})).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "取消任务" }));
    fireEvent.click(screen.getByRole("button", { name: "确认取消任务" }));
    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledWith(expect.objectContaining({
      action: "cancel", taskId: "task-switchback-counter", expectedTaskRevision: 8,
    })));
  });

  it("does not infer cancellation authority from a lost Session", () => {
    renderWorker({
      worker: worker({ status: "lost", task_status: "waiting_user", run_status: "failed", turn_status: "failed" }),
      availableActions: [], transient: [],
    });
    expect(screen.queryByRole("button", { name: "取消任务" })).not.toBeInTheDocument();
  });

  it("renders layered execution state and transient activity", () => {
    const live: TransientDisplayDelta = {
      schema_version: "frontier.transient_display_delta.v1",
      display_stream_id: "display-1",
      part_id: "part-live",
      base_checkpoint_version: 1,
      transient_sequence: 1,
      delta_type: "text_delta",
      payload: { text: "Running focused integration tests" },
      emitted_at: "2026-07-23T00:00:00Z",
    };
    renderWorker({ worker: worker({ task_status: "delivered", run_status: "completed", turn_status: "completed" }), transient: [live] });

    expect(screen.getByLabelText("Execution status")).toHaveTextContent("TaskDelivered");
    expect(screen.getByLabelText("Execution status")).toHaveTextContent("RunCompleted");
    expect(screen.getByText("Running focused integration tests")).toBeInTheDocument();
  });

  it.each([
    ["closed", 1, "Not started", "Status unavailable"],
    ["expired", 2, "Not started", "Status unavailable"],
    ["closed", 1, "No active runtime", "No active runtime"],
    ["closed", 1, "Terminating", "Terminating"],
    ["allocating", 0, "Not started", "Not started"],
    ["interactive", 1, "Active", "Active"],
  ] as const)("shows runtime history for %s at generation %i with health %s", (status, generation, health, label) => {
    renderWorker({ worker: worker({ status, runtime_generation: generation, runtime_health: health }), transient: [] });
    expect(screen.getByText(`${label} · Generation ${generation}`)).toBeInTheDocument();
  });

  it.each(["lost", "interactive", "idle"])("honors a close receipt over a stale %s snapshot", async (status) => {
    const detail = worker({
      status, runtime_generation: 1, artifacts: [],
      ...(status === "lost" ? { task_status: "cancelled" } : {
        task_status: undefined, task_revision: undefined, bound_task_id: undefined,
      }),
    });
    const identity = { worker_session_id: detail.worker_session_id };
    const receipt = deferred<Response>();
    const refresh = vi.fn().mockRejectedValue(new Error("detail unavailable"));
    const close = vi.spyOn(globalThis, "fetch").mockImplementation(async (url, init) => {
      if (!String(url).endsWith("/close")) return new Response(null, { status: 404 });
      if (init?.method === "POST") return receipt.promise;
      return Response.json({ ...identity, session_revision: detail.session_revision, can_close: true });
    });
    try {
      renderWorker({ worker: detail, onStale: refresh });
      if (status === "lost") expect(screen.getByText(/运行环境清理完成后/)).toBeVisible();
      const diagnostics = screen.getByText("运行诊断");
      fireEvent.click(diagnostics);
      fireEvent.click(await screen.findByRole("button", { name: "关闭会话" }));
      fireEvent.click(screen.getByRole("button", { name: "确认关闭" }));
      fireEvent.click(diagnostics);
      await waitFor(() => expect(screen.queryByLabelText("Diagnostics")).toBeNull());
      receipt.resolve(Response.json({ ...identity, closed_revision: detail.session_revision + 1 }));
      await screen.findByText("会话已关闭，仅可查看对话。");
      fireEvent.click(diagnostics);
      expect(await screen.findByText("会话已关闭")).toBeVisible();
      expect(refresh).toHaveBeenCalledOnce();
      expect(screen.getByText("Awaiting refresh · Generation 1")).toBeVisible();
      expect(screen.queryByText(/运行环境清理完成后/)).toBeNull();
      if (status === "lost") expect(screen.getByLabelText("Cancelled")).toBeVisible();
      else expect(screen.getByLabelText("Closed")).toHaveClass("status-danger");
    } finally {
      close.mockRestore();
    }
  });

  it("renders the persisted runtime network profile without destination claims", () => {
    renderWorker({ worker: worker({
      network_profile: {
        id: "trusted_full_network_v1",
        revision: 1,
        digest: "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
        enforcement_status: "active",
      },
    }), transient: [] });
    expect(screen.getByLabelText("Execution status")).toHaveTextContent("Trusted Full Network V1 · Active");
    expect(screen.queryByText(/destination|host|url/i)).not.toBeInTheDocument();
  });

  it("renders recovery generation, attempt, continuity and evidence", () => {
    renderWorker({ worker: worker({
      status: "recovering",
      runtime_generation: 2,
      runtime_recovery: {
        status: "recovering_runtime",
        phase: "reattaching",
        failed_generation: 1,
        replacement_generation: 2,
        attempt_count: 1,
        continuity_status: "pending",
        evidence_at: "2026-07-26T09:00:00Z",
      },
    }), transient: [] });
    expect(screen.getByLabelText("Runtime recovery")).toHaveTextContent("Recovering Runtime");
    expect(screen.getByLabelText("Runtime recovery")).toHaveTextContent("Reattaching");
    expect(screen.getByLabelText("Runtime recovery")).toHaveTextContent("Generation 1 → 2");
    expect(screen.getByLabelText("Runtime recovery")).toHaveTextContent("Attempt 1/1");
    expect(screen.getByLabelText("Runtime recovery")).toHaveTextContent("Pending");
    expect(screen.getByLabelText("Execution status")).toHaveTextContent("RecoveryRecovering Runtime");
  });

  it.each([0, 1])("does not infer a replacement from an exhausted recovery with %i attempt(s)", (attempts) => {
    renderWorker({ worker: worker({
      status: "waiting_user",
      runtime_generation: 1,
      runtime_recovery: {
        status: "runtime_recovery_failed",
        phase: "exhausted",
        failed_generation: 1,
        attempt_count: attempts,
        continuity_status: "unproven",
        evidence_at: "2026-07-26T09:00:00Z",
        outcome_reason: attempts ? "replacement_provision_failed" : "runtime_fencing_failed",
      },
      waiting_user: {
        reason: "runtime_recovery_failed",
        message: "Runtime recovery stopped after its single safe replacement attempt.",
        allowed_actions: ["reply", "cancel"],
      },
    }), transient: [] });

    const recovery = screen.getByLabelText("Runtime recovery");
    expect(recovery).toHaveTextContent(`Attempt ${attempts}/1`);
    expect(recovery).toHaveTextContent(attempts ? "Replacement provisioning failed" : "Failed Runtime fencing could not be proven");
    expect(screen.getByText(/Check whether earlier actions took effect before continuing/)).toBeInTheDocument();
    expect(screen.queryByText(/after its single safe replacement attempt/)).not.toBeInTheDocument();
  });

  it.each([
    { status: "waiting_user", generation: 2, continuity: "proven" },
    { status: "waiting_user", generation: 3, continuity: "unproven" },
    { status: "running", generation: 2, continuity: "unproven" },
  ] as const)("hides a resolved or outdated recovery for $status, generation $generation, $continuity", ({ status, generation, continuity }) => {
    renderWorker({ worker: worker({
      status,
      runtime_generation: generation,
      runtime_recovery: {
        status: "runtime_recovered",
        phase: "recovered",
        failed_generation: 1,
        replacement_generation: 2,
        attempt_count: 1,
        continuity_status: continuity,
        outcome_reason: continuity === "proven" ? "replacement_runtime_stable" : "recovery_continuity_unproven",
        evidence_at: "2026-07-26T09:00:00Z",
      },
      waiting_user: status === "waiting_user" ? {
        reason: "worker_waiting_user",
        message: "Worker needs input before it can continue.",
        allowed_actions: ["reply", "cancel"],
      } : undefined,
    }), transient: [] });

    expect(screen.queryByLabelText("Runtime recovery")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Execution status")).toHaveTextContent("RecoveryRuntime Recovered");
  });

  it("renders failed recovery continuity without exposing an unsanitized outcome", () => {
    renderWorker({ worker: worker({
      status: "waiting_user",
      runtime_generation: 2,
      runtime_recovery: {
        status: "runtime_recovery_failed",
        phase: "exhausted",
        failed_generation: 1,
        replacement_generation: 2,
        attempt_count: 1,
        continuity_status: "unproven",
        evidence_at: "2026-07-26T09:00:00Z",
        outcome_reason: "provider_secret=do-not-render",
      },
    }), transient: [] });

    const recovery = screen.getByLabelText("Runtime recovery");
    expect(recovery).toHaveTextContent("Runtime Recovery Failed");
    expect(recovery).toHaveTextContent("Exhausted");
    expect(recovery).toHaveTextContent("Generation 1 → 2");
    expect(recovery).toHaveTextContent("Unproven");
    expect(recovery).toHaveTextContent("Recovery details are unavailable");
    expect(recovery).not.toHaveTextContent("provider_secret");
    expect(recovery).not.toHaveTextContent("do-not-render");
  });

  it("exposes a focused layout with a bounded execution scroller", () => {
    renderWorker({ worker: worker({ artifacts: [] }), transient: [] });

    const page = screen.getByRole("main");
    expect(page).toHaveAttribute("data-layout", "worker-focused");
    const execution = page.querySelector("[data-region='worker-execution']");
    expect(execution).toHaveClass("worker-execution-scroll");
    expect(execution).toContainElement(screen.getByLabelText("Worker timeline"));
  });

  it("exposes a keyboard-operable bounded workbench separator", () => {
    const viewport = vi.spyOn(window, "innerWidth", "get").mockReturnValue(1280);
    try {
      renderWorker({ worker: worker({ artifacts: [] }), transient: [] });

      const separator = screen.getByRole("separator", { name: "Resize conversation panel" });
      expect(separator).toHaveAttribute("aria-orientation", "vertical");
      expect(separator).toHaveAttribute("aria-valuemin", "300");
      expect(separator).toHaveAttribute("aria-valuemax", "540");
      expect(separator).toHaveAttribute("aria-valuenow", "360");

      for (let index = 0; index < 30; index += 1) fireEvent.keyDown(separator, { key: "ArrowLeft" });
      expect(separator).toHaveAttribute("aria-valuenow", "540");

      fireEvent.keyDown(separator, { key: "ArrowRight" });
      expect(separator).toHaveAttribute("aria-valuenow", "516");

      for (let index = 0; index < 30; index += 1) fireEvent.keyDown(separator, { key: "ArrowRight" });
      expect(separator).toHaveAttribute("aria-valuenow", "300");
    } finally {
      viewport.mockRestore();
    }
  });

  it("clamps the workbench rail when the viewport narrows without growing it on expansion", () => {
    let viewportWidth = 1280;
    const viewport = vi.spyOn(window, "innerWidth", "get").mockImplementation(() => viewportWidth);
    const removeListener = vi.spyOn(window, "removeEventListener");
    try {
      const view = renderWorker({ worker: worker({ artifacts: [] }), transient: [] });
      const separator = screen.getByRole("separator", { name: "Resize conversation panel" });
      const page = screen.getByRole("main");

      for (let index = 0; index < 30; index += 1) fireEvent.keyDown(separator, { key: "ArrowLeft" });
      expect(separator).toHaveAttribute("aria-valuenow", "540");

      viewportWidth = 900;
      fireEvent(window, new Event("resize"));
      expect(separator).toHaveAttribute("aria-valuemax", "300");
      expect(separator).toHaveAttribute("aria-valuenow", "300");
      expect(page).toHaveStyle({ "--workbench-width": "300px" });

      viewportWidth = 1400;
      fireEvent(window, new Event("resize"));
      expect(separator).toHaveAttribute("aria-valuemax", "540");
      expect(separator).toHaveAttribute("aria-valuenow", "300");

      view.unmount();
      expect(removeListener).toHaveBeenCalledWith("resize", expect.any(Function));
    } finally {
      removeListener.mockRestore();
      viewport.mockRestore();
    }
  });

  it("shows actionable waiting-user state without marking the Session terminal", () => {
    renderWorker({ worker: worker({
      status: "waiting_user",
      status_tone: "waiting",
      waiting_user: {
        reason: "approval_required",
        message: "Publishing this branch needs your approval.",
        allowed_actions: ["approve", "cancel"],
      },
    }), transient: [] });

    expect(screen.getByRole("heading", { name: "Needs your input" })).toBeInTheDocument();
    expect(screen.getByText("Publishing this branch needs your approval.")).toBeInTheDocument();
    expect(screen.getByText("Session remains available for follow-up")).toBeInTheDocument();
  });

  it.each([
    ["closed", "会话已关闭，仅可查看对话。"],
    ["expired", "会话已过期，仅可查看对话。"],
    ["lost", "运行环境已中断，暂时无法发送消息。"],
    ["recovering", "运行环境恢复中，暂时无法发送消息。"],
  ])("withholds follow-up in a %s Session with historical Run and Turn IDs", (status, notice) => {
    renderWorker({ worker: worker({ status, task_status: "completed", run_status: "completed", turn_status: "completed" }) });
    expect(screen.getByText(notice)).toBeInTheDocument();
    expect(screen.queryByLabelText("Continue with this worker")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Send" })).not.toBeInTheDocument();
    expect(screen.queryByText("Session remains available for follow-up")).not.toBeInTheDocument();
  });

  it("keeps exact-Session follow-up available after the Task is terminal", async () => {
    const onCommand = vi.fn().mockResolvedValue({ command_id: "command-follow-up", status: "accepted" });
    renderWorker({
      worker: worker({ task_status: "completed", task_status_label: undefined, status: "idle", status_tone: "neutral" }),
      availableActions: [{ action: "worker.follow_up", target_id: "session-local-01", expected_revision: 14 }],
      onCommand,
      transient: [],
    });
    fireEvent.change(screen.getByRole("textbox", { name: "Continue with this worker" }), { target: { value: "Explain the patch" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    await waitFor(() => expect(onCommand).toHaveBeenCalledWith(expect.objectContaining({ action: "follow-up", content: "Explain the patch" })));
    expect(screen.getByLabelText("Execution status")).toHaveTextContent("TaskAccepted");
  });

  it("keeps an unknown Worker message across unrelated Task and Approval changes", async () => {
    const onCommand = vi.fn().mockRejectedValue(new GatewayCommandError("network_error"));
    const followUpAction = { action: "worker.follow_up", target_id: "session-local-01", expected_revision: 14 };
    const unrelatedApproval: ApprovalRequest = {
      approval_request_id: "approval-worker-unrelated",
      revision: 1,
      capability: "artifact.publish",
      target: "artifact-unrelated",
      effect: "external_write",
      reason: "Unrelated to the Worker message.",
      expires_at: "2099-07-26T09:00:00Z",
      scope_options: ["once"],
    };
    const view = renderWorker({
      worker: worker({ artifacts: [], task_status: "completed" }),
      availableActions: [followUpAction],
      onCommand,
      transient: [],
    });
    fireEvent.change(screen.getByRole("textbox", { name: "Continue with this worker" }), {
      target: { value: "Keep this exact Worker message" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    const initialRetry = await screen.findByRole("button", { name: "Retry" });
    await waitFor(() => expect(initialRetry).toBeEnabled());
    const original = onCommand.mock.calls[0][0];

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({
            artifacts: [],
            task_status: "delivered",
            task_revision: 9,
            approvals: [unrelatedApproval],
          })}
          availableActions={[
            { ...followUpAction },
            { action: "task.accept", target_id: "task-switchback-counter", expected_revision: 9 },
            { action: "worker.approval", target_id: "approval-worker-unrelated", expected_revision: 1 },
          ]}
          onCommand={onCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );

    const retry = screen.getByRole("button", { name: "Retry" });
    await waitFor(() => expect(retry).toBeEnabled());
    fireEvent.click(retry);
    await waitFor(() => expect(onCommand).toHaveBeenCalledTimes(2));
    expect(onCommand.mock.calls[1][0]).toEqual(original);
  });

  it("does not revive an unknown Worker message after its A-B-A authority changes", async () => {
    const onCommand = vi.fn().mockRejectedValue(new GatewayCommandError("network_error"));
    const view = renderWorker({
      worker: worker({ artifacts: [], task_status: "completed" }),
      availableActions: [{ action: "worker.follow_up", target_id: "session-local-01", expected_revision: 14 }],
      onCommand,
      transient: [],
    });
    fireEvent.change(screen.getByRole("textbox", { name: "Continue with this worker" }), {
      target: { value: "Preserve this draft but retire its old intent" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    const retry = await screen.findByRole("button", { name: "Retry" });
    await waitFor(() => expect(retry).toBeEnabled());
    const oldIdempotencyKey = onCommand.mock.calls[0][0].idempotencyKey;

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], task_status: "completed", session_revision: 15 })}
          availableActions={[{ action: "worker.follow_up", target_id: "session-local-01", expected_revision: 15 }]}
          onCommand={onCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], task_status: "completed", session_revision: 14 })}
          availableActions={[{ action: "worker.follow_up", target_id: "session-local-01", expected_revision: 14 }]}
          onCommand={onCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );

    await waitFor(() => expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument());
    expect(screen.getByRole("textbox", { name: "Continue with this worker" }))
      .toHaveValue("Preserve this draft but retire its old intent");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(onCommand).toHaveBeenCalledTimes(2));
    expect(onCommand.mock.calls[1][0].idempotencyKey).not.toBe(oldIdempotencyKey);
  });

  it("starts a new Turn on the waiting Run only after explicit input", async () => {
    const onTaskContinue = vi.fn().mockResolvedValue({ command_id: "resume", status: "accepted" });
    const onCommand = vi.fn();
    renderWorker({
      worker: worker({ artifacts: [], status: "waiting_user", task_status: "waiting_user",
        run_status: "waiting_user", turn_status: "failed" }),
      availableActions: [{ action: "task.continue", target_id: "task-switchback-counter",
        expected_revision: 8, metadata: { interaction_kinds: ["chat"] } }],
      onCommand, onTaskContinue, transient: [],
    });
    expect(screen.getByRole("button", { name: "继续当前 WorkerRun" })).toBeVisible();
    expect(screen.getByText(/操作可能已生效/)).toBeVisible();
    const send = screen.getByRole("button", { name: "Send" });
    expect(send).toBeDisabled();
    fireEvent.change(screen.getByRole("textbox", { name: "Continue with this worker" }), {
      target: { value: "保留修改，交付补丁" },
    });
    expect(onTaskContinue).not.toHaveBeenCalled();
    fireEvent.click(send);
    await waitFor(() => expect(onTaskContinue).toHaveBeenCalledTimes(1));
    expect(onTaskContinue).toHaveBeenCalledWith(expect.objectContaining({
      workerRunId: "run-03", expectedRunRevision: 7, agentTurnId: "turn-05",
      expectedTurnRevision: 3, expectedTaskRevision: 8, expectedSessionRevision: 14,
      interactionKind: "chat", message: "保留修改，交付补丁",
    }));
    expect(onCommand).not.toHaveBeenCalled();
  });

  it("continues a delivered bound Task through the exact Task authority", async () => {
    const onTaskContinue = vi.fn().mockResolvedValue({ command_id: "command-continue", status: "accepted" });
    const onCommand = vi.fn();
    renderWorker({
      worker: worker({ artifacts: [] }),
      availableActions: [{
        action: "task.continue",
        target_id: "task-switchback-counter",
        expected_revision: 8,
        metadata: { interaction_kinds: ["chat", "rework"] },
      }],
      onCommand,
      onTaskContinue,
      transient: [],
    });
    fireEvent.change(screen.getByRole("textbox", { name: "Continue with this worker" }), {
      target: { value: "Explain the verification result" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    await waitFor(() => expect(onTaskContinue).toHaveBeenCalledWith(expect.objectContaining({
      taskId: "task-switchback-counter",
      expectedTaskRevision: 8,
      workerSessionId: "session-local-01",
      expectedSessionRevision: 14,
      workerRunId: "run-03",
      expectedRunRevision: 7,
      agentTurnId: "turn-05",
      expectedTurnRevision: 3,
      interactionKind: "chat",
      message: "Explain the verification result",
    })));
    expect(onCommand).not.toHaveBeenCalled();
  });

  it("fences pending Task-delivery mutations across continuation, accept, and rework", () => {
    renderWorker({
      worker: worker({ artifacts: [] }),
      availableActions: [
        {
          action: "task.continue",
          target_id: "task-switchback-counter",
          expected_revision: 8,
          metadata: { interaction_kinds: ["chat"] },
        },
        { action: "task.accept", target_id: "task-switchback-counter", expected_revision: 8 },
        { action: "task.rework", target_id: "task-switchback-counter", expected_revision: 8 },
      ],
      pendingCommands: [{
        commandId: "command-accept",
        action: "accept",
        submittedAt: "2026-07-26T09:00:00Z",
      }],
      transient: [],
    });

    fireEvent.change(screen.getByRole("textbox", { name: "Continue with this worker" }), {
      target: { value: "Do not submit against the old Task revision" },
    });
    fireEvent.change(screen.getByRole("textbox", { name: "Request changes message" }), {
      target: { value: "Needs another pass" },
    });
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Accept" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Request changes" })).toBeDisabled();
  });

  it("keeps an independent Task review action available while approval projection is pending", () => {
    renderWorker({
      worker: worker({
        artifacts: [],
        approvals: [{
          approval_request_id: "approval-1",
          revision: 4,
          capability: "github.branch_write",
          target: "github.com/acme/switchback:refs/heads/review",
          effect: "external_write",
          reason: "Publish the reviewed patch.",
          expires_at: "2099-07-26T09:00:00Z",
          scope_options: ["once"],
        }],
      }),
      availableActions: [
        { action: "worker.approval", target_id: "approval-1", expected_revision: 4 },
        { action: "task.accept", target_id: "task-switchback-counter", expected_revision: 8 },
      ],
      pendingCommands: [{
        commandId: "command-approval",
        action: "approval",
        submittedAt: "2026-07-26T09:00:00Z",
      }],
      transient: [],
    });

    expect(screen.getByRole("button", { name: "Approve once" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Accept" })).toBeEnabled();
  });

  it("retries an unknown Task decision with the same intent and fences conflicting actions", async () => {
    const randomUUID = vi.spyOn(globalThis.crypto, "randomUUID")
      .mockReturnValueOnce("00000000-0000-4000-8000-000000000041")
      .mockReturnValueOnce("00000000-0000-4000-8000-000000000042");
    const onTaskCommand = vi.fn()
      .mockRejectedValueOnce(new GatewayCommandError("network_error"))
      .mockResolvedValueOnce({ command_id: "command-accept", status: "accepted" });
    renderWorker({
      worker: worker({ artifacts: [] }),
      availableActions: [
        {
          action: "task.continue",
          target_id: "task-switchback-counter",
          expected_revision: 8,
          metadata: { interaction_kinds: ["chat"] },
        },
        { action: "task.accept", target_id: "task-switchback-counter", expected_revision: 8 },
        { action: "task.rework", target_id: "task-switchback-counter", expected_revision: 8 },
      ],
      onTaskCommand,
      transient: [],
    });
    fireEvent.change(screen.getByRole("textbox", { name: "Request changes message" }), {
      target: { value: "Do not create a conflicting rework intent" },
    });
    fireEvent.change(screen.getByRole("textbox", { name: "Continue with this worker" }), {
      target: { value: "Do not create a conflicting continuation intent" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));

    const retry = await screen.findByRole("button", { name: "Retry Task decision" });
    await waitFor(() => expect(retry).toBeEnabled());
    expect(screen.getByRole("button", { name: "Accept" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Request changes" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    fireEvent.click(retry);

    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledTimes(2));
    expect(onTaskCommand.mock.calls[1][0]).toEqual(onTaskCommand.mock.calls[0][0]);
    expect(randomUUID).toHaveBeenCalledOnce();
    await waitFor(() => expect(screen.getByRole("button", { name: "Accept" })).toBeEnabled());
    expect(screen.getByRole("button", { name: "Request changes" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
  });

  it("releases an exact same-key retry attempt when its delta wins the retry HTTP race", async () => {
    vi.spyOn(globalThis.crypto, "randomUUID")
      .mockReturnValue("00000000-0000-4000-8000-000000000043");
    const accepted = deferred<{ command_id: string; status: string }>();
    const onTaskCommand = vi.fn()
      .mockRejectedValueOnce(new GatewayCommandError("network_error"))
      .mockImplementationOnce(() => accepted.promise);
    const pageProps: ComponentProps<typeof WorkerDetailPage> = {
      worker: worker({ artifacts: [] }),
      availableActions: [
        { action: "task.accept", target_id: "task-switchback-counter", expected_revision: 8 },
      ],
      onTaskCommand,
      transient: [],
    };
    const view = renderWorker(pageProps);
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));

    const retry = await screen.findByRole("button", { name: "Retry Task decision" });
    const firstRequest = onTaskCommand.mock.calls[0][0];
    const exactPending = {
      clientCommandId: firstRequest.idempotencyKey,
      action: firstRequest.action,
      scopeKey: taskDecisionScopeKeyFor(
        firstRequest.action,
        firstRequest.taskId,
        pageProps.worker.worker_session_id,
      ),
      submittedAt: "2026-07-30T05:00:00Z",
    };
    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage {...pageProps} pendingCommands={[exactPending]} />
      </ThemeProvider>,
    );
    await waitFor(() => expect(retry).toBeEnabled());
    fireEvent.click(retry);
    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledTimes(2));

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage {...pageProps} pendingCommands={[]} />
      </ThemeProvider>,
    );
    await act(async () => {
      accepted.resolve({ command_id: "command-accept-retry", status: "accepted" });
      await accepted.promise;
    });

    await waitFor(() => expect(screen.getByRole("button", { name: "Accept" })).toBeEnabled());
  });

  it("keeps the unknown Task fence under unchanged authority and releases it only after revision changes", async () => {
    const onTaskCommand = vi.fn().mockRejectedValue(new GatewayCommandError("network_error"));
    const view = renderWorker({
      worker: worker({ artifacts: [] }),
      availableActions: [
        {
          action: "task.continue",
          target_id: "task-switchback-counter",
          expected_revision: 8,
          metadata: { interaction_kinds: ["chat"] },
        },
        { action: "task.accept", target_id: "task-switchback-counter", expected_revision: 8 },
      ],
      onTaskCommand,
      transient: [],
    });
    fireEvent.change(screen.getByRole("textbox", { name: "Continue with this worker" }), {
      target: { value: "Continue only after the prior decision is abandoned" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));

    const retry = await screen.findByRole("button", { name: "Retry Task decision" });
    await waitFor(() => expect(retry).toBeEnabled());
    expect(screen.queryByRole("button", { name: "Abandon Task decision retry" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [] })}
          availableActions={[
            {
              action: "task.continue",
              target_id: "task-switchback-counter",
              expected_revision: 8,
              metadata: { interaction_kinds: ["chat"] },
            },
            { action: "task.accept", target_id: "task-switchback-counter", expected_revision: 8 },
          ]}
          onTaskCommand={onTaskCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    const retryAfterRerender = screen.getByRole("button", { name: "Retry Task decision" });
    await waitFor(() => expect(retryAfterRerender).toBeEnabled());
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], task_revision: 9 })}
          availableActions={[
            {
              action: "task.continue",
              target_id: "task-switchback-counter",
              expected_revision: 9,
              metadata: { interaction_kinds: ["chat"] },
            },
            { action: "task.accept", target_id: "task-switchback-counter", expected_revision: 9 },
          ]}
          onTaskCommand={onTaskCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    await waitFor(() => expect(screen.queryByRole("button", { name: "Retry Task decision" })).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
  });

  it("keeps an unknown Task decision across unrelated Approval authority changes", async () => {
    const onTaskCommand = vi.fn().mockRejectedValue(new GatewayCommandError("network_error"));
    const unrelatedApproval: ApprovalRequest = {
      approval_request_id: "approval-unrelated",
      revision: 1,
      capability: "github.branch_write",
      target: "github.com/acme/switchback:refs/heads/unrelated",
      effect: "external_write",
      reason: "Unrelated approval authority.",
      expires_at: "2099-07-26T09:00:00Z",
      scope_options: ["once"],
    };
    const taskAction = { action: "task.accept", target_id: "task-switchback-counter", expected_revision: 8 };
    const view = renderWorker({
      worker: worker({ artifacts: [], approvals: [] }),
      availableActions: [taskAction],
      onTaskCommand,
      transient: [],
    });
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    const initialRetry = await screen.findByRole("button", { name: "Retry Task decision" });
    await waitFor(() => expect(initialRetry).toBeEnabled());
    const original = onTaskCommand.mock.calls[0][0];

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({
            artifacts: [],
            approvals: [unrelatedApproval],
            status: "idle",
            runtime_generation: 2,
          })}
          availableActions={[
            { ...taskAction },
            { action: "worker.approval", target_id: "approval-unrelated", expected_revision: 1 },
          ]}
          onTaskCommand={onTaskCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    const retryAfterFirstRerender = screen.getByRole("button", { name: "Retry Task decision" });
    await waitFor(() => expect(retryAfterFirstRerender).toBeEnabled());
    expect(screen.getByRole("button", { name: "Accept" })).toBeDisabled();

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({
            artifacts: [],
            approvals: [{ ...unrelatedApproval, revision: 2, target: "github.com/acme/switchback:refs/heads/changed" }],
          })}
          availableActions={[
            { ...taskAction },
            { action: "worker.approval", target_id: "approval-unrelated", expected_revision: 2 },
          ]}
          onTaskCommand={onTaskCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    const retry = screen.getByRole("button", { name: "Retry Task decision" });
    await waitFor(() => expect(retry).toBeEnabled());
    fireEvent.click(retry);
    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledTimes(2));
    expect(onTaskCommand.mock.calls[1][0]).toEqual(original);
  });

  it("keeps Approval A retry authority across unrelated Approval B changes", async () => {
    const onCommand = vi.fn().mockRejectedValue(new GatewayCommandError("network_error"));
    const approvalA: ApprovalRequest = {
      approval_request_id: "approval-a",
      revision: 4,
      capability: "github.branch_write",
      target: "github.com/acme/switchback:refs/heads/a",
      effect: "external_write",
      reason: "Approval A.",
      expires_at: "2099-07-26T09:00:00Z",
      scope_options: ["once"],
    };
    const approvalB: ApprovalRequest = {
      ...approvalA,
      approval_request_id: "approval-b",
      revision: 1,
      target: "github.com/acme/switchback:refs/heads/b",
      reason: "Approval B.",
    };
    const actionA = { action: "worker.approval", target_id: "approval-a", expected_revision: 4 };
    const view = renderWorker({
      worker: worker({ artifacts: [], approvals: [approvalA] }),
      availableActions: [actionA],
      onCommand,
      transient: [],
    });
    fireEvent.click(screen.getByRole("button", { name: "Approve once" }));
    const initialRetry = await screen.findByRole("button", { name: "Retry approval decision" });
    await waitFor(() => expect(initialRetry).toBeEnabled());
    const original = onCommand.mock.calls[0][0];

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], approvals: [approvalA, approvalB] })}
          availableActions={[
            { ...actionA },
            { action: "worker.approval", target_id: "approval-b", expected_revision: 1 },
          ]}
          onCommand={onCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    const retryAfterFirstRerender = screen.getByRole("button", { name: "Retry approval decision" });
    await waitFor(() => expect(retryAfterFirstRerender).toBeEnabled());

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({
            artifacts: [],
            approvals: [approvalA, { ...approvalB, revision: 2, capability: "artifact.publish" }],
          })}
          availableActions={[
            { ...actionA },
            { action: "worker.approval", target_id: "approval-b", expected_revision: 2 },
          ]}
          onCommand={onCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    const retry = screen.getByRole("button", { name: "Retry approval decision" });
    await waitFor(() => expect(retry).toBeEnabled());
    fireEvent.click(retry);
    await waitFor(() => expect(onCommand).toHaveBeenCalledTimes(2));
    expect(onCommand.mock.calls[1][0]).toEqual(original);
  });

  it("scopes unknown Approval retries and accepted-pending fences to the exact Approval owner", async () => {
    const retryA = deferred<{ command_id: string; status: "accepted" }>();
    const approvalA: ApprovalRequest = {
      approval_request_id: "approval-owner-a",
      revision: 4,
      capability: "github.branch_write",
      target: "github.com/acme/switchback:refs/heads/a",
      effect: "external_write",
      reason: "Approval owner A.",
      expires_at: "2099-07-26T09:00:00Z",
      scope_options: ["once"],
    };
    const approvalB: ApprovalRequest = {
      ...approvalA,
      approval_request_id: "approval-owner-b",
      revision: 2,
      target: "github.com/acme/switchback:refs/heads/b",
      reason: "Approval owner B.",
    };
    const onCommand = vi.fn()
      .mockRejectedValueOnce(new GatewayCommandError("network_error"))
      .mockResolvedValueOnce({ command_id: "command-approval-b", status: "accepted" })
      .mockReturnValueOnce(retryA.promise);
    renderWorker({
      worker: worker({ artifacts: [], approvals: [approvalA, approvalB] }),
      availableActions: [
        { action: "worker.approval", target_id: approvalA.approval_request_id, expected_revision: approvalA.revision },
        { action: "worker.approval", target_id: approvalB.approval_request_id, expected_revision: approvalB.revision },
      ],
      onCommand,
      transient: [],
    });
    const itemA = screen.getByText("Approval owner A.").closest(".approval-item");
    const itemB = screen.getByText("Approval owner B.").closest(".approval-item");
    expect(itemA).not.toBeNull();
    expect(itemB).not.toBeNull();

    fireEvent.click(within(itemA as HTMLElement).getByRole("button", { name: "Approve once" }));
    const retry = await within(itemA as HTMLElement).findByRole("button", { name: "Retry approval decision" });
    const approveB = within(itemB as HTMLElement).getByRole("button", { name: "Approve once" });
    await waitFor(() => expect(retry).toBeEnabled());
    expect(approveB).toBeEnabled();

    fireEvent.click(approveB);
    await waitFor(() => expect(onCommand).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(approveB).toBeEnabled());
    await waitFor(() => expect(retry).toBeEnabled());

    fireEvent.click(retry);
    await waitFor(() => expect(onCommand).toHaveBeenCalledTimes(3));
    expect(onCommand.mock.calls[2][0]).toEqual(onCommand.mock.calls[0][0]);
    await act(async () => {
      retryA.reject(new GatewayCommandError("network_error"));
      await retryA.promise.catch(() => undefined);
    });

    expect(approveB).toBeEnabled();
  });

  it("does not let Approval B pending projection block Approval A same-key retry", async () => {
    const approvalA: ApprovalRequest = {
      approval_request_id: "approval-pending-a",
      revision: 4,
      capability: "github.branch_write",
      target: "github.com/acme/switchback:refs/heads/a",
      effect: "external_write",
      reason: "Approval pending A.",
      expires_at: "2099-07-26T09:00:00Z",
      scope_options: ["once"],
    };
    const approvalB: ApprovalRequest = {
      ...approvalA,
      approval_request_id: "approval-pending-b",
      revision: 2,
      target: "github.com/acme/switchback:refs/heads/b",
      reason: "Approval pending B.",
    };
    const onCommand = vi.fn().mockRejectedValue(new GatewayCommandError("network_error"));
    const view = renderWorker({
      worker: worker({ artifacts: [], approvals: [approvalA, approvalB] }),
      availableActions: [
        { action: "worker.approval", target_id: approvalA.approval_request_id, expected_revision: approvalA.revision },
        { action: "worker.approval", target_id: approvalB.approval_request_id, expected_revision: approvalB.revision },
      ],
      onCommand,
      transient: [],
    });
    const itemA = screen.getByText("Approval pending A.").closest(".approval-item");
    expect(itemA).not.toBeNull();
    fireEvent.click(within(itemA as HTMLElement).getByRole("button", { name: "Approve once" }));
    const retry = await within(itemA as HTMLElement).findByRole("button", { name: "Retry approval decision" });
    await waitFor(() => expect(retry).toBeEnabled());

    const pendingB = [{
      commandId: "command-pending-b",
      action: "approval",
      scopeKey: "approval:approval-pending-b",
      submittedAt: "2026-07-26T09:00:00Z",
    }];
    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], approvals: [approvalA, approvalB] })}
          availableActions={[
            { action: "worker.approval", target_id: approvalA.approval_request_id, expected_revision: approvalA.revision },
            { action: "worker.approval", target_id: approvalB.approval_request_id, expected_revision: approvalB.revision },
          ]}
          pendingCommands={pendingB}
          onCommand={onCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );

    const retryAfterRerender = within(itemA as HTMLElement)
      .getByRole("button", { name: "Retry approval decision" });
    await waitFor(() => expect(retryAfterRerender).toBeEnabled());
  });

  it("releases an accepted Approval attempt before replica pending and keeps pending scoped to its owner", async () => {
    const approvalA: ApprovalRequest = {
      approval_request_id: "approval-direct-a",
      revision: 4,
      capability: "github.branch_write",
      target: "github.com/acme/switchback:refs/heads/a",
      effect: "external_write",
      reason: "Direct Approval A.",
      expires_at: "2099-07-26T09:00:00Z",
      scope_options: ["once"],
    };
    const approvalB: ApprovalRequest = {
      ...approvalA,
      approval_request_id: "approval-direct-b",
      revision: 2,
      target: "github.com/acme/switchback:refs/heads/b",
      reason: "Direct Approval B.",
    };
    const onCommand = vi.fn()
      .mockResolvedValue({ command_id: "command-direct-a", status: "accepted" });
    const pageProps: ComponentProps<typeof WorkerDetailPage> = {
      worker: worker({ artifacts: [], approvals: [approvalA, approvalB] }),
      availableActions: [
        { action: "worker.approval", target_id: approvalA.approval_request_id, expected_revision: approvalA.revision },
        { action: "worker.approval", target_id: approvalB.approval_request_id, expected_revision: approvalB.revision },
      ],
      onCommand,
      transient: [],
    };
    const view = renderWorker(pageProps);

    const approvalItem = (reason: string) => {
      const item = screen.getByText(reason).closest(".approval-item");
      expect(item).not.toBeNull();
      return item as HTMLElement;
    };
    fireEvent.click(within(approvalItem(approvalA.reason)).getByRole("button", { name: "Approve once" }));
    await waitFor(() => expect(onCommand).toHaveBeenCalledOnce());
    await waitFor(() => expect(
      within(approvalItem(approvalA.reason)).getByRole("button", { name: "Approve once" }),
    ).toBeEnabled());
    expect(
      within(approvalItem(approvalB.reason)).getByRole("button", { name: "Approve once" }),
    ).toBeEnabled();

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          {...pageProps}
          pendingCommands={[{
            commandId: "command-direct-a",
            clientCommandId: onCommand.mock.calls[0][0].idempotencyKey,
            action: "approval",
            scopeKey: `approval:${approvalA.approval_request_id}`,
            submittedAt: "2026-07-30T05:00:00Z",
          }]}
        />
      </ThemeProvider>,
    );

    await waitFor(() => expect(
      within(approvalItem(approvalA.reason)).getByRole("button", { name: "Approve once" }),
    ).toBeDisabled());
    expect(
      within(approvalItem(approvalB.reason)).getByRole("button", { name: "Approve once" }),
    ).toBeEnabled();
  });

  it("rejects a stale unknown approval outcome after the in-flight request authority is replaced", async () => {
    const request = deferred<{ command_id: string; status: "accepted" }>();
    const onCommand = vi.fn().mockReturnValue(request.promise);
    const firstApproval: ApprovalRequest = {
      approval_request_id: "approval-1",
      revision: 4,
      capability: "github.branch_write",
      target: "github.com/acme/switchback:refs/heads/review",
      effect: "external_write",
      reason: "Publish the reviewed patch.",
      expires_at: "2099-07-26T09:00:00Z",
      scope_options: ["once"],
    };
    const nextApproval: ApprovalRequest = {
      ...firstApproval,
      approval_request_id: "approval-2",
      revision: 1,
      target: "github.com/acme/switchback:refs/heads/next",
    };
    const view = renderWorker({
      worker: worker({ artifacts: [], approvals: [firstApproval] }),
      availableActions: [{ action: "worker.approval", target_id: "approval-1", expected_revision: 4 }],
      onCommand,
      transient: [],
    });
    fireEvent.click(screen.getByRole("button", { name: "Approve once" }));
    await waitFor(() => expect(onCommand).toHaveBeenCalledOnce());

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], approvals: [nextApproval] })}
          availableActions={[{ action: "worker.approval", target_id: "approval-2", expected_revision: 1 }]}
          onCommand={onCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    expect(screen.getByText("github.com/acme/switchback:refs/heads/next")).toBeInTheDocument();

    request.reject(new GatewayCommandError("network_error"));

    await waitFor(() => expect(screen.getByRole("button", { name: "Approve once" })).toBeEnabled());
  });

  it("treats an exact approval A after A-B-A as a new authority incarnation", async () => {
    const firstRequest = deferred<{ command_id: string; status: "accepted" }>();
    const currentRequest = deferred<{ command_id: string; status: "accepted" }>();
    const onCommand = vi.fn()
      .mockReturnValueOnce(firstRequest.promise)
      .mockReturnValueOnce(currentRequest.promise);
    const approvalA: ApprovalRequest = {
      approval_request_id: "approval-aba",
      revision: 4,
      capability: "github.branch_write",
      target: "github.com/acme/switchback:refs/heads/aba",
      effect: "external_write",
      reason: "Publish the reviewed patch.",
      expires_at: "2099-07-26T09:00:00Z",
      scope_options: ["once"],
    };
    const actionA = [{ action: "worker.approval", target_id: "approval-aba", expected_revision: 4 }];
    const view = renderWorker({
      worker: worker({ artifacts: [], approvals: [approvalA] }),
      availableActions: actionA,
      onCommand,
      transient: [],
    });
    fireEvent.click(screen.getByRole("button", { name: "Approve once" }));
    await waitFor(() => expect(onCommand).toHaveBeenCalledOnce());

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], approvals: [] })}
          availableActions={[]}
          onCommand={onCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], approvals: [{ ...approvalA }] })}
          availableActions={[{ ...actionA[0] }]}
          onCommand={onCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );

    const currentApprove = await screen.findByRole("button", { name: "Approve once" });
    expect(currentApprove).toBeEnabled();
    fireEvent.click(currentApprove);
    await waitFor(() => expect(onCommand).toHaveBeenCalledTimes(2));
    await act(async () => {
      currentRequest.resolve({ command_id: "command-current", status: "accepted" });
      await currentRequest.promise;
    });
    expect(screen.getByRole("button", { name: "Approve once" })).toBeEnabled();

    await act(async () => {
      firstRequest.reject(new GatewayCommandError("network_error"));
      await firstRequest.promise.catch(() => undefined);
    });

    expect(screen.queryByRole("button", { name: "Retry approval decision" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Approve once" })).toBeEnabled();
  });

  it("rejects a stale unknown Task retry outcome after the exact Task authority disappears", async () => {
    const retryRequest = deferred<{ command_id: string; status: "accepted" }>();
    const onTaskCommand = vi.fn()
      .mockRejectedValueOnce(new GatewayCommandError("network_error"))
      .mockReturnValueOnce(retryRequest.promise);
    const view = renderWorker({
      worker: worker({ artifacts: [] }),
      availableActions: [
        { action: "task.accept", target_id: "task-switchback-counter", expected_revision: 8 },
        {
          action: "task.continue",
          target_id: "task-switchback-counter",
          expected_revision: 8,
          metadata: { interaction_kinds: ["chat"] },
        },
      ],
      onTaskCommand,
      transient: [],
    });
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    const retry = await screen.findByRole("button", { name: "Retry Task decision" });
    await waitFor(() => expect(retry).toBeEnabled());
    fireEvent.click(retry);
    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledTimes(2));

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], task_revision: 9 })}
          availableActions={[{
            action: "task.continue",
            target_id: "task-switchback-counter",
            expected_revision: 9,
            metadata: { interaction_kinds: ["chat"] },
          }]}
          onTaskCommand={onTaskCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    fireEvent.change(screen.getByRole("textbox", { name: "Continue with this worker" }), {
      target: { value: "Continue under the new Task authority" },
    });

    await act(async () => {
      retryRequest.reject(new GatewayCommandError("network_error"));
      await retryRequest.promise.catch(() => undefined);
    });

    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
  });

  it("evicts a deferred Task retry across A-B-A before its late unknown outcome", async () => {
    const retryRequest = deferred<{ command_id: string; status: "accepted" }>();
    const onTaskCommand = vi.fn()
      .mockRejectedValueOnce(new GatewayCommandError("network_error"))
      .mockReturnValueOnce(retryRequest.promise)
      .mockResolvedValueOnce({ command_id: "command-current", status: "accepted" });
    const actionA = [{ action: "task.accept", target_id: "task-switchback-counter", expected_revision: 8 }];
    const view = renderWorker({
      worker: worker({ artifacts: [] }),
      availableActions: actionA,
      onTaskCommand,
      transient: [],
    });
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    const retry = await screen.findByRole("button", { name: "Retry Task decision" });
    await waitFor(() => expect(retry).toBeEnabled());
    fireEvent.click(retry);
    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledTimes(2));

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], task_revision: 9 })}
          availableActions={[{ action: "task.accept", target_id: "task-switchback-counter", expected_revision: 9 }]}
          onTaskCommand={onTaskCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], task_revision: 8 })}
          availableActions={[{ ...actionA[0] }]}
          onTaskCommand={onTaskCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    expect(await screen.findByRole("button", { name: "Accept" })).toBeEnabled();

    await act(async () => {
      retryRequest.reject(new GatewayCommandError("network_error"));
      await retryRequest.promise.catch(() => undefined);
    });

    expect(screen.queryByRole("button", { name: "Retry Task decision" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Accept" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledTimes(3));
  });

  it("does not let a stale successful Task retry clear the current A-B-A fence", async () => {
    const retryRequest = deferred<{ command_id: string; status: "accepted" }>();
    const currentRequest = deferred<{ command_id: string; status: "accepted" }>();
    const onTaskCommand = vi.fn()
      .mockRejectedValueOnce(new GatewayCommandError("network_error"))
      .mockReturnValueOnce(retryRequest.promise)
      .mockReturnValueOnce(currentRequest.promise);
    const actionA = [{ action: "task.accept", target_id: "task-switchback-counter", expected_revision: 8 }];
    const view = renderWorker({
      worker: worker({ artifacts: [] }),
      availableActions: actionA,
      onTaskCommand,
      transient: [],
    });
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    const retry = await screen.findByRole("button", { name: "Retry Task decision" });
    await waitFor(() => expect(retry).toBeEnabled());
    fireEvent.click(retry);
    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledTimes(2));

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], task_revision: 9 })}
          availableActions={[{ action: "task.accept", target_id: "task-switchback-counter", expected_revision: 9 }]}
          onTaskCommand={onTaskCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], task_revision: 8 })}
          availableActions={[{ ...actionA[0] }]}
          onTaskCommand={onTaskCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    const currentAccept = await screen.findByRole("button", { name: "Accept" });
    expect(currentAccept).toBeEnabled();
    fireEvent.click(currentAccept);
    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledTimes(3));
    await act(async () => {
      currentRequest.resolve({ command_id: "command-current", status: "accepted" });
      await currentRequest.promise;
    });
    expect(screen.getByRole("button", { name: "Accept" })).toBeEnabled();

    await act(async () => {
      retryRequest.resolve({ command_id: "command-stale-retry", status: "accepted" });
      await retryRequest.promise;
    });

    expect(screen.queryByRole("button", { name: "Retry Task decision" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Accept" })).toBeEnabled();
  });

  it.each(["initial accept", "same-key retry"] as const)(
    "remounts Task review authority on Session A to B and isolates a late deferred %s settlement",
    async (attemptKind) => {
    const sessionA = deferred<{ command_id: string; status: "accepted" }>();
    const sessionB = deferred<{ command_id: string; status: "accepted" }>();
    const onTaskCommand = attemptKind === "same-key retry"
      ? vi.fn()
        .mockRejectedValueOnce(new GatewayCommandError("network_error"))
        .mockReturnValueOnce(sessionA.promise)
        .mockReturnValueOnce(sessionB.promise)
      : vi.fn()
        .mockReturnValueOnce(sessionA.promise)
        .mockReturnValueOnce(sessionB.promise);
    const taskAction = {
      action: "task.accept",
      target_id: "task-switchback-counter",
      expected_revision: 8,
    };
    const view = renderWorker({
      worker: worker({ artifacts: [], worker_session_id: "session-a" }),
      availableActions: [taskAction],
      onTaskCommand,
      transient: [],
    });
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    if (attemptKind === "same-key retry") {
      const retry = await screen.findByRole("button", { name: "Retry Task decision" });
      await waitFor(() => expect(retry).toBeEnabled());
      fireEvent.click(retry);
    }
    const callsBeforeSwitch = attemptKind === "same-key retry" ? 2 : 1;
    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledTimes(callsBeforeSwitch));

    view.rerender(
      <ThemeProvider>
        <WorkerDetailPage
          worker={worker({ artifacts: [], worker_session_id: "session-b" })}
          availableActions={[{ ...taskAction }]}
          onTaskCommand={onTaskCommand}
          transient={[]}
        />
      </ThemeProvider>,
    );
    const acceptB = screen.getByRole("button", { name: "Accept" });
    expect(acceptB).toBeEnabled();
    fireEvent.click(acceptB);
    await waitFor(() => expect(onTaskCommand).toHaveBeenCalledTimes(callsBeforeSwitch + 1));

    await act(async () => {
      sessionB.resolve({ command_id: "command-session-b", status: "accepted" });
      await sessionB.promise;
    });
    expect(acceptB).toBeEnabled();

    await act(async () => {
      sessionA.reject(new GatewayCommandError("network_error"));
      await sessionA.promise.catch(() => undefined);
    });

    expect(screen.queryByRole("button", { name: "Retry Task decision" })).not.toBeInTheDocument();
    expect(acceptB).toBeEnabled();
    },
  );
});
