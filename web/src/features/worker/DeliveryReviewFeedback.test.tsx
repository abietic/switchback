import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { DeliveryReviewFeedback } from "./DeliveryReviewFeedback";

const report = { task_id: "task-1", artifact_id: "report-1", worker_run_id: "run-1", checksum: `sha256:${"a".repeat(64)}` };
const revised = { ...report, artifact_id: "report-2", worker_run_id: "run-2", checksum: `sha256:${"b".repeat(64)}` };
const finding = { code: "market-window", summary: "Disclose the scenario parameters." };

function receipt(artifact = report, findings = [finding]) {
  return {
    schema_version: "gateway.delivery_review.v1", reviewer: "argus",
    artifact_id: artifact.artifact_id, artifact_sha256: artifact.checksum.slice(7), worker_run_id: artifact.worker_run_id,
    expected_task_revision: 4, review_run_id: "argus-1", review_result_sha256: "c".repeat(64),
    recorded_at: "2026-11-30T23:57:07.79821+08:00", verdict: findings.length ? "rework_required" : "passed", findings,
  };
}

function progress(state: string, artifact = report) {
  return Response.json({
    code: "target_unavailable",
    review_status: {
      state, artifact_id: artifact.artifact_id, worker_run_id: artifact.worker_run_id,
      artifact_sha256: artifact.checksum.slice(7),
    },
  }, { status: 404 });
}

afterEach(() => { vi.unstubAllGlobals(); });

it("reads the selected frozen Artifact and removes its findings before the next response", async () => {
  let resolveNext!: (response: Response) => void;
  const request = vi.fn()
    .mockResolvedValueOnce(Response.json(receipt()))
    .mockReturnValueOnce(new Promise<Response>((resolve) => { resolveNext = resolve; }));
  vi.stubGlobal("fetch", request);
  const { rerender } = render(<DeliveryReviewFeedback artifact={report} />);
  expect(await screen.findByText(finding.summary)).toBeInTheDocument();
  expect(request).toHaveBeenCalledWith("/api/v1/tasks/task-1/artifacts/report-1/delivery-review", expect.objectContaining({ cache: "no-store" }));
  rerender(<DeliveryReviewFeedback artifact={revised} />);
  expect(screen.queryByText(finding.summary)).toBeNull();
  expect(screen.getByText("Checking Argus review…")).toBeInTheDocument();
  await act(() => resolveNext(Response.json(receipt(revised, []))));
  expect(screen.getByText("Argus review passed.")).toBeInTheDocument();
});

it("ignores a late response after selecting a sibling patch without a receipt", async () => {
  let resolveOld!: (response: Response) => void;
  const request = vi.fn()
    .mockReturnValueOnce(new Promise<Response>((resolve) => { resolveOld = resolve; }))
    .mockResolvedValueOnce(Response.json({ code: "target_unavailable" }, { status: 404 }));
  vi.stubGlobal("fetch", request);
  const { rerender } = render(<DeliveryReviewFeedback artifact={report} />);
  const signal = request.mock.calls[0][1].signal as AbortSignal;
  rerender(<DeliveryReviewFeedback artifact={{ ...report, artifact_id: "patch-1" }} />);
  expect(await screen.findByText("No Argus review recorded for this artifact.")).toBeInTheDocument();
  expect(signal.aborted).toBe(true);
  await act(() => resolveOld(Response.json(receipt())));
  expect(screen.queryByText(finding.summary)).toBeNull();
  expect(screen.getByText("No Argus review recorded for this artifact.")).toBeInTheDocument();
});

it.each([
  { artifact_id: "report-2" },
  { artifact_sha256: "b".repeat(64) },
  { worker_run_id: "other-run" },
])("rejects a receipt for mismatched frozen metadata %j", async (wrong) => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(Response.json({ ...receipt(), ...wrong })));
  render(<DeliveryReviewFeedback artifact={report} />);
  expect(await screen.findByRole("alert")).toHaveTextContent("Unable to read the Argus review.");
  expect(screen.queryByText(finding.summary)).toBeNull();
});

it("keeps a service failure distinct from absence and retries the same Artifact", async () => {
  const request = vi.fn()
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
    .mockResolvedValueOnce(Response.json(receipt()));
  vi.stubGlobal("fetch", request);
  render(<DeliveryReviewFeedback artifact={report} />);
  expect(await screen.findByRole("alert")).toHaveTextContent("Unable to read the Argus review.");
  expect(screen.queryByText("No Argus review recorded for this artifact.")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Check Argus review" }));
  expect(await screen.findByText(finding.summary)).toBeInTheDocument();
  expect(request.mock.calls[0][0]).toBe(request.mock.calls[1][0]);
});

it("refreshes a queued and retrying review until the job fails", async () => {
  vi.useFakeTimers();
  try {
    const request = vi.fn()
      .mockResolvedValueOnce(progress("queued"))
      .mockResolvedValueOnce(progress("retrying"))
      .mockResolvedValueOnce(progress("failed"));
    vi.stubGlobal("fetch", request);
    render(<DeliveryReviewFeedback artifact={report} />);
    await act(async () => {});
    expect(screen.getByRole("status")).toHaveTextContent("Argus 审核已排队。");
    await act(() => vi.advanceTimersByTimeAsync(3000));
    expect(screen.getByRole("status")).toHaveTextContent("Argus 正在等待重试。");
    await act(() => vi.advanceTimersByTimeAsync(3000));
    expect(screen.getByRole("alert")).toHaveTextContent("Argus 审核失败，未生成回执。");
    await act(() => vi.advanceTimersByTimeAsync(6000));
    expect(request).toHaveBeenCalledTimes(3);
  } finally {
    vi.useRealTimers();
  }
});

it("does not render a running job belonging to another frozen report", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(progress("running", revised)));
  render(<DeliveryReviewFeedback artifact={report} />);
  expect(await screen.findByRole("alert")).toHaveTextContent("Unable to read the Argus review.");
});

const patch = { ...report, type: "patch" as const, artifact_id: "patch-1" };
const observation = {
  schema_version: "gateway.patch_review.v1", reviewer: "argus", task_id: patch.task_id, task_revision: 4,
  artifact_id: patch.artifact_id, worker_run_id: patch.worker_run_id, artifact_sha256: patch.checksum.slice(7),
  base_commit: "1".repeat(40), source_sha256: "2".repeat(64), result_sha256: "3".repeat(64), policy_sha256: "4".repeat(64),
  review_id: "patch-" + "5".repeat(64), previous_review_id: "", assessment: "inconclusive", coverage: "partial",
  profile: "patch-pi.v1", dimensions: ["correctness"], findings: [],
};

it("keeps an advisory review separate from a report and clears it on version change", async () => {
  const request = vi.fn().mockResolvedValueOnce(Response.json(observation))
    .mockResolvedValueOnce(Response.json({ code: "target_unavailable" }, { status: 404 }));
  vi.stubGlobal("fetch", request);
  const { rerender } = render(<DeliveryReviewFeedback artifact={patch} />);
  expect(await screen.findByText("部分覆盖，结论未定")).toBeVisible();
  expect(request).toHaveBeenCalledWith("/api/v1/tasks/task-1/artifacts/patch-1/patch-review", expect.objectContaining({ cache: "no-store" }));
  expect(screen.queryByText("Argus review passed.")).toBeNull();
  rerender(<DeliveryReviewFeedback artifact={{ ...patch, artifact_id: "patch-2" }} />);
  expect(screen.queryByText("部分覆盖，结论未定")).toBeNull();
  expect(await screen.findByText("这版补丁暂无可读回执。")).toBeVisible();
});

it.each([
  { task_id: "other" }, { worker_run_id: "other" }, { artifact_id: "other" },
  { artifact_sha256: "b".repeat(64) }, { task_revision: 0 }, { previous_review_id: observation.review_id },
  { assessment: "no_findings" }, { coverage: "complete" }, { findings: [{ path: "x.go", side: "new", line: 0 }] },
])("rejects inconsistent patch evidence %o", async (changes) => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(Response.json({ ...observation, ...changes })));
  render(<DeliveryReviewFeedback artifact={patch} />);
  expect(await screen.findByRole("alert")).toHaveTextContent("无法核验");
});

it("reports full coverage with no findings as an observation only", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(Response.json({ ...observation, coverage: "complete", assessment: "no_findings" })));
  render(<DeliveryReviewFeedback artifact={patch} />);
  expect(await screen.findByText("评审范围内未发现问题")).toBeVisible();
  expect(screen.queryByText("Argus review passed.")).toBeNull();
});

it("polls a pending patch until the independently verified observation arrives", async () => {
  vi.useFakeTimers();
  try {
    const request = vi.fn()
      .mockResolvedValueOnce(progress("queued", patch))
      .mockResolvedValueOnce(progress("running", patch))
      .mockResolvedValueOnce(progress("retrying", patch))
      .mockResolvedValueOnce(Response.json(observation));
    vi.stubGlobal("fetch", request);
    render(<DeliveryReviewFeedback artifact={patch} />);
    await act(async () => {});
    expect(screen.getByRole("status")).toHaveTextContent("这版补丁已排队");
    await act(() => vi.advanceTimersByTimeAsync(3000));
    expect(screen.getByRole("status")).toHaveTextContent("正在评审这版补丁");
    await act(() => vi.advanceTimersByTimeAsync(3000));
    expect(screen.getByRole("status")).toHaveTextContent("将重试这版补丁");
    await act(() => vi.advanceTimersByTimeAsync(3000));
    expect(screen.getByText("部分覆盖，结论未定")).toBeVisible();
    await act(() => vi.advanceTimersByTimeAsync(12000));
    expect(request).toHaveBeenCalledTimes(4);
  } finally {
    vi.useRealTimers();
  }
});

it.each([
  ["failed", "这版补丁评审失败"],
  ["superseded", "这版补丁的评审已结束"],
  ["unavailable", "这版补丁暂无可读回执"],
  ["wrong", "无法核验"],
  ["unknown", "无法核验"],
])("stops polling for %s patch progress", async (state, text) => {
  vi.useFakeTimers();
  try {
    const response = state === "unavailable"
      ? Response.json({ code: "target_unavailable" }, { status: 404 })
      : state === "wrong" ? progress("running", { ...patch, worker_run_id: "other" }) : progress(state, patch);
    const request = vi.fn().mockResolvedValueOnce(response);
    vi.stubGlobal("fetch", request);
    render(<DeliveryReviewFeedback artifact={patch} />);
    await act(async () => {});
    await act(() => vi.advanceTimersByTimeAsync(30000));
    expect(screen.getByText(text, { exact: false })).toBeVisible();
    expect(request).toHaveBeenCalledTimes(1);
  } finally {
    vi.useRealTimers();
  }
});

it("aborts an in-flight poll and never replaces a newer patch with late progress", async () => {
  vi.useFakeTimers();
  try {
    let finish!: (response: Response) => void;
    const request = vi.fn()
      .mockResolvedValueOnce(progress("running", patch))
      .mockReturnValueOnce(new Promise<Response>(resolve => { finish = resolve; }))
      .mockResolvedValueOnce(Response.json({ ...observation, artifact_id: "patch-2" }));
    vi.stubGlobal("fetch", request);
    const { rerender } = render(<DeliveryReviewFeedback artifact={patch} />);
    await act(async () => {});
    await act(() => vi.advanceTimersByTimeAsync(3000));
    rerender(<DeliveryReviewFeedback artifact={{ ...patch, artifact_id: "patch-2" }} />);
    expect(request.mock.calls[1][1].signal.aborted).toBe(true);
    await act(() => finish(progress("retrying", patch)));
    await act(() => vi.advanceTimersByTimeAsync(15000));
    expect(screen.getByText("部分覆盖，结论未定")).toBeVisible();
    expect(request).toHaveBeenCalledTimes(3);
  } finally {
    vi.useRealTimers();
  }
});

it("recovers transient read failures without interpreting them as review failures", async () => {
  vi.useFakeTimers();
  try {
    const request = vi.fn()
      .mockRejectedValueOnce(new TypeError("offline"))
      .mockResolvedValueOnce(new Response(null, {status: 503}))
      .mockResolvedValueOnce(Response.json(observation));
    vi.stubGlobal("fetch", request);
    render(<DeliveryReviewFeedback artifact={patch} />);
    await act(async () => {});
    expect(screen.getByRole("status")).toHaveTextContent("正在重试读取评审状态");
    await act(() => vi.advanceTimersByTimeAsync(9000));
    expect(screen.getByText("部分覆盖，结论未定")).toBeVisible();
    expect(request).toHaveBeenCalledTimes(3);
  } finally {
    vi.useRealTimers();
  }
});
