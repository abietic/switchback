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
