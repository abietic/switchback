import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ArtifactSummary, TransientDisplayDelta, WorkerTimelinePage, WorkerTimelineTurn } from "../../api/contracts";
import { WorkerTimeline } from "./WorkerTimeline";

afterEach(() => vi.unstubAllGlobals());

describe("WorkerTimeline", () => {
  it("shows Agent Markdown and keeps long safe Tool output collapsed", () => {
    const turn: WorkerTimelineTurn = {
      worker_run_id: "run-1", agent_turn_id: "turn-1", display_stream_id: "display-1",
      status: "completed", started_at: "2026-07-25T00:00:00Z", prompt: "Inspect the workspace",
      checkpoint_version: 3, checkpoint_complete: true, backfill_status: "online",
      parts: [
        {
          schema_version: "frontier.display_part.v1", part_id: "agent-1", part_type: "text",
          part_revision: 1, ordinal: 0, lifecycle_status: "completed", critical: false,
          payload: { content: "## Result\nAll tests passed.", format: "markdown" },
          created_at: "2026-07-25T00:00:01Z", updated_at: "2026-07-25T00:00:02Z",
        },
        {
          schema_version: "frontier.display_part.v1", part_id: "tool-1", part_type: "tool",
          part_revision: 2, ordinal: 1, lifecycle_status: "completed", critical: false,
          payload: { title: "Run tests", duration_ms: 1200, output: "x".repeat(2048), output_truncated: true,
            exit_code: 0, tool_call_ref: "5d7963c4f471e142" },
          created_at: "2026-07-25T00:00:01Z", updated_at: "2026-07-25T00:00:02Z",
        },
      ],
    };
    const { container } = render(<WorkerTimeline
      workerSessionId="session-1"
      initialGroups={[turn]}
      initialHasMore={false}
      transient={[]}
      onArtifact={vi.fn()}
    />);
    expect(screen.getByRole("heading", { name: "Result" })).toBeInTheDocument();
    const details = container.querySelector("details");
    expect(details).not.toHaveAttribute("open");
    fireEvent.click(screen.getByText("Run tests"));
    expect(details).toHaveAttribute("open");
    expect(screen.getByText("5d7963c4f471e142")).toBeVisible();
    expect(screen.getByText("退出码").nextElementSibling).toHaveTextContent(/^0$/);
    expect(screen.getByText("输出片段（已截断）")).toBeVisible();
    expect(screen.getByText("x".repeat(2048))).toBeInTheDocument();
  });

  it("keeps a marker in tool output separate from the preview truncation flag", () => {
    const group = turn(1);
    const output = "BEGIN\n[truncated]\nexit code 0";
    group.parts = [{ ...group.parts[0], part_type: "tool",
      payload: { title: "Show log", output, output_truncated: false, exit_code: 3 } }];
    render(<WorkerTimeline workerSessionId="session-1" initialGroups={[group]}
      initialHasMore={false} transient={[]} onArtifact={vi.fn()} />);
    fireEvent.click(screen.getByText("Show log"));
    expect(screen.getByText("输出片段").closest(".tool-details")?.querySelector("pre")?.textContent).toBe(output);
    expect(screen.queryByText("跳到末尾")).toBeNull();
    expect(screen.getByText("退出码").nextElementSibling).toHaveTextContent(/^3$/);
  });

  it("keeps nonzero exits and never infers success from a completed tool", () => {
    const group = turn(1);
    group.parts = [3, "0", null, undefined].map((exit_code, ordinal) => ({
      ...group.parts[0], part_id: "tool-" + ordinal, ordinal, part_type: "tool", lifecycle_status: "completed",
      payload: { title: "Run command", exit_code },
    }));
    render(<WorkerTimeline workerSessionId="session-1" initialGroups={[group]}
      initialHasMore={false} transient={[]} onArtifact={vi.fn()} />);
    expect(screen.getByText("退出码").nextElementSibling).toHaveTextContent(/^3$/);
    expect(screen.queryByText("调用标识")).toBeNull();
  });

  it("keeps a report marker in the Worker input separate from the Agent reply", () => {
    const delivery = turn(1);
    const marker = ":::switchback-reports-v1";
    delivery.prompt = `逐项核验\n\nOnly for multiple reports, start with ${marker}.`;
    delivery.parts = [
      { ...delivery.parts[0], part_type: "reasoning_summary", part_id: "summary", payload: { content: "检查中" } },
      { ...delivery.parts[0], part_type: "text", payload: { content: "**通过**\n\n核验结束" } },
    ];
    render(<WorkerTimeline workerSessionId="session-1" initialGroups={[delivery]}
      initialHasMore={false} transient={[]} onArtifact={vi.fn()} />);

    const input = screen.getByRole("article", { name: "本轮输入" });
    expect(within(input).getByText("本轮输入")).toBeVisible();
    expect(input.querySelector("p")?.textContent).toBe(delivery.prompt);
    expect(within(input).queryByText("你")).not.toBeInTheDocument();
    const reply = screen.getByRole("article", { name: "Agent 回复" });
    const summary = screen.getByRole("article", { name: "推理摘要" });
    expect(within(summary).getByText("推理摘要")).toBeVisible();
    expect(within(reply).getByText("Agent 回复")).toBeVisible();
    expect(within(reply).getByText("核验结束")).toBeVisible();
    expect(reply).not.toHaveTextContent(marker);
    expect(screen.queryByText("查看原始交付数据")).not.toBeInTheDocument();
  });

  it("collapses completed named report output and links the exact frozen reports", () => {
    const delivery = turn(1);
    const first = delivery.parts[0];
    const raw = ':::switchback-reports-v1\n[{"key":"B","markdown":"# B"},{"key":"A","markdown":"# A"}]';
    delivery.parts = [
      { ...first, part_id: "wire", part_type: "text", payload: { content: raw } },
      first,
      { ...first, part_id: "sibling", payload: { artifact_id: "artifact-b", label: "Stage report" } },
    ];
    const a: ArtifactSummary = {
      artifact_id: "artifact-1", label: "Report A", report_key: "A", type: "report",
      size_bytes: 3, checksum: "sha256:" + "a".repeat(64), completeness: "complete",
      worker_run_id: delivery.worker_run_id, agent_turn_id: delivery.agent_turn_id,
    };
    const b = { ...a, artifact_id: "artifact-b", label: "Report B", report_key: "B" };
    const onArtifact = vi.fn();
    const show = (artifacts: ArtifactSummary[]) => <WorkerTimeline
      workerSessionId="session-1" initialGroups={[delivery]} initialHasMore={false}
      artifacts={artifacts} transient={[]} onArtifact={onArtifact}
    />;
    const view = render(show([a, b]));
    const details = screen.getByText("查看原始交付数据").closest("details");
    expect(details).not.toHaveAttribute("open");
    expect(details?.querySelector("pre")?.textContent).toBe(raw);
    fireEvent.click(screen.getByRole("button", { name: "Report B" }));
    expect(onArtifact).toHaveBeenCalledWith(b.artifact_id);
    expect(screen.getByRole("button", { name: "Report A" })).toBeInTheDocument();

    view.rerender(show([a, { ...b, agent_turn_id: "another-turn" }]));
    expect(screen.queryByText("查看原始交付数据")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Durable Worker history")).toHaveTextContent(":::switchback-reports-v1");
  });

  it("renders durable checkpoint history separately from a transient overlay", () => {
    const turn: WorkerTimelineTurn = {
      worker_run_id: "run-durable", agent_turn_id: "turn-durable", display_stream_id: "display-durable",
      status: "running", started_at: "2026-07-25T00:00:00Z", prompt: "Use durable history",
      checkpoint_version: 4, checkpoint_complete: true, backfill_status: "online",
      parts: [{
        schema_version: "frontier.display_part.v1", part_id: "part-durable", part_type: "text",
        part_revision: 2, ordinal: 0, lifecycle_status: "completed", critical: false,
        payload: { content: "Durable checkpoint text" },
        created_at: "2026-07-25T00:00:01Z", updated_at: "2026-07-25T00:00:02Z",
      }],
    };
    const transient: TransientDisplayDelta = {
      schema_version: "frontier.transient_display_delta.v1",
      display_stream_id: "display-live",
      part_id: "part-live",
      base_checkpoint_version: 1,
      transient_sequence: 1,
      delta_type: "text_delta",
      payload: { text: "Transient overlay text" },
      emitted_at: "2026-07-25T00:00:03Z",
    };
    render(<WorkerTimeline
      workerSessionId="session-1"
      initialGroups={[turn]}
      initialHasMore={false}
      transient={[transient]}
      onArtifact={vi.fn()}
    />);

    expect(screen.getByLabelText("Durable Worker history")).toHaveTextContent("Durable checkpoint text");
    expect(screen.getByLabelText("Live Worker activity")).toHaveTextContent("Transient overlay text");
    expect(screen.getByLabelText("Live Worker activity")).not.toHaveTextContent("Durable checkpoint text");
  });

  it("retains the focused turn and its artifact as the latest twenty-turn window moves", async () => {
    const fetchPage = vi.fn().mockResolvedValue(timelineResponse({ turns: [turn(1)], has_more: false }));
    vi.stubGlobal("fetch", fetchPage);
    const onArtifact = vi.fn();
    const makeTimeline = (newest: number, oldest: number) => <WorkerTimeline
      workerSessionId="session-1"
      initialGroups={newestFirst(newest, oldest)}
      initialCursor={`cursor-${oldest}`}
      initialHasMore={true}
      transient={[]}
      onArtifact={onArtifact}
    />;
    const { rerender } = render(makeTimeline(21, 2));
    const navigation = within(screen.getByRole("navigation", { name: "Conversation turns" }));
    fireEvent.click(navigation.getAllByRole("button")[1]);
    const focused = () => screen.getByRole("region", { name: "Agent turn turn-2" });
    expect(focused()).toBeInTheDocument();

    rerender(makeTimeline(22, 3));
    expect(focused()).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Agent turn turn-22" })).not.toBeInTheDocument();
    fireEvent.click(within(focused()).getByRole("button", { name: "Frozen report 2" }));
    expect(onArtifact).toHaveBeenCalledWith("artifact-2");

    fireEvent.click(screen.getByRole("button", { name: "Load older activity" }));
    await navigation.findByRole("button", { name: /^Turn 1\s*Completed$/ });
    expect(fetchPage).toHaveBeenCalledWith(
      "/api/v1/views/worker_detail/session-1/timeline?before=cursor-2&limit=20",
      expect.objectContaining({ signal: expect.any(AbortSignal) }),
    );
    expect(navigation.getByRole("button", { name: /^Turn 2\s*Completed$/ })).toHaveAttribute("aria-pressed", "true");
    fireEvent.click(navigation.getByRole("button", { name: "All turns" }));
    const history = within(screen.getByLabelText("Durable Worker history"));
    expect(history.getAllByRole("region")).toHaveLength(22);
    expect(history.getAllByRole("region").map((region) => region.getAttribute("aria-label")))
      .toEqual(Array.from({ length: 22 }, (_, index) => `Agent turn turn-${index + 1}`));

    rerender(makeTimeline(23, 4));
    expect(history.getAllByRole("region")).toHaveLength(23);
    expect(history.getByRole("region", { name: "Agent turn turn-1" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load older activity" })).not.toBeInTheDocument();
  });

  it("restarts pagination at the new boundary when the latest window skips ahead", async () => {
    let finishEarlierPage!: (result: Response) => void;
    const earlierPage = new Promise<Response>((resolve) => { finishEarlierPage = resolve; });
    const fetchPage = vi.fn<typeof fetch>()
      .mockReturnValueOnce(earlierPage)
      .mockResolvedValueOnce(timelineResponse({ turns: newestFirst(23, 4), next_cursor: "cursor-4", has_more: true }));
    vi.stubGlobal("fetch", fetchPage);
    const makeTimeline = (newest: number, oldest: number) => <WorkerTimeline
      workerSessionId="session-1"
      initialGroups={newestFirst(newest, oldest)}
      initialCursor={`cursor-${oldest}`}
      initialHasMore={true}
      transient={[]}
      onArtifact={vi.fn()}
    />;
    const { rerender } = render(makeTimeline(21, 2));
    fireEvent.click(screen.getByRole("button", { name: "Load older activity" }));
    const oldRequest = fetchPage.mock.calls[0][1]?.signal;

    rerender(makeTimeline(43, 24));
    expect(oldRequest?.aborted).toBe(true);
    expect(screen.queryByRole("region", { name: "Agent turn turn-21" })).not.toBeInTheDocument();
    await act(async () => finishEarlierPage(timelineResponse({ turns: [turn(1)], has_more: false })));
    expect(screen.queryByRole("region", { name: "Agent turn turn-1" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Load older activity" }));
    expect(fetchPage.mock.calls[1][0]).toBe("/api/v1/views/worker_detail/session-1/timeline?before=cursor-24&limit=20");
    await waitFor(() => expect(screen.getByRole("region", { name: "Agent turn turn-23" })).toBeInTheDocument());
    expect(within(screen.getByLabelText("Durable Worker history")).getAllByRole("region")).toHaveLength(40);
  });
});

function turn(index: number): WorkerTimelineTurn {
  const started = new Date(Date.UTC(2026, 6, 25, 0, index)).toISOString();
  return {
    worker_run_id: `run-${index}`, agent_turn_id: `turn-${index}`, display_stream_id: `display-${index}`,
    status: "completed", started_at: started, terminal_at: started, prompt: `Prompt ${index}`,
    checkpoint_version: 1, checkpoint_complete: true, backfill_status: "online",
    parts: [{
      schema_version: "frontier.display_part.v1", part_id: `part-${index}`, part_type: "artifact",
      part_revision: 1, ordinal: 0, lifecycle_status: "completed", critical: false,
      payload: { artifact_id: `artifact-${index}`, label: `Frozen report ${index}` },
      created_at: started, updated_at: started,
    }],
  };
}

function newestFirst(newest: number, oldest: number): WorkerTimelineTurn[] {
  return Array.from({ length: newest - oldest + 1 }, (_, index) => turn(newest - index));
}

function timelineResponse(page: WorkerTimelinePage): Response {
  return new Response(JSON.stringify(page), { status: 200 });
}

it("opens the frozen artifact from an older page only for a server-bound target", async () => {
  const target = { artifact_id: "artifact-original", source_worker_run_id: "run-original", artifact_sha256: "f".repeat(64) };
  const older = { ...turn(1), rework_target: target };
  const latest = { ...turn(2), prompt: "Artifact: artifact-in-text" };
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(timelineResponse({ turns: [older], has_more: false })));
  const select = vi.fn();
  render(<WorkerTimeline workerSessionId="session-1" initialGroups={[latest]} initialCursor="cursor-2" initialHasMore transient={[]} onArtifact={select} />);
  expect(screen.queryByRole("group", { name: "Rework target" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Load older activity" }));
  const group = await screen.findByRole("group", { name: "Rework target" });
  fireEvent.click(within(group).getByRole("button", { name: target.artifact_id }));
  expect(select).toHaveBeenCalledWith(target.artifact_id);
  expect(group).toHaveTextContent(target.source_worker_run_id);
  expect(group).toHaveTextContent(target.artifact_sha256);
});
