import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ComponentProps } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type {
  ArtifactDetailData,
  ArtifactReviewOutcome,
  ArtifactSummary,
  ProjectionSnapshot,
} from "../../../api/contracts";
import { ThemeControls, ThemeProvider } from "../../../providers/ThemeProvider";
import { ArtifactWorkbench } from "./ArtifactWorkbench";

interface MockFileDiffProps {
  fileDiff?: {
    name?: string;
  };
  options?: {
    themeType?: "dark" | "light";
  };
}

const fileDiffRender = vi.hoisted(() => vi.fn<(props: MockFileDiffProps) => void>());

vi.mock("@pierre/diffs/react", () => ({
  FileDiff: (props: MockFileDiffProps) => {
    fileDiffRender(props);
    return null;
  },
}));

const artifact: ArtifactSummary = {
  artifact_id: "artifact-1", type: "report", label: "Stage report",
  size_bytes: 12, checksum: `sha256:${"a".repeat(64)}`,
  completeness: "complete", worker_run_id: "run-1", agent_turn_id: "turn-1",
  runtime_generation: 1, generated_at: "2026-07-25T00:00:00Z",
};

afterEach(() => {
  fileDiffRender.mockReset();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.localStorage.clear();
  document.documentElement.classList.remove("dark");
  delete document.documentElement.dataset.theme;
  document.documentElement.style.colorScheme = "";
});

describe("ArtifactWorkbench", () => {
  it("compares the preceding version of the same report even with interleaved tasks and other reports", async () => {
    const first = { ...artifact, task_id: "task", report_key: "B" };
    const other = { ...first, artifact_id: "a", report_key: "A" };
    const foreign = { ...first, artifact_id: "foreign", task_id: "other-task" };
    const last = { ...first, artifact_id: "b2", worker_run_id: "run-2", agent_turn_id: "turn-2",
      generated_at: "2026-07-26T00:00:00Z" };
    const artifacts = [last, other, foreign, first];
    mockArtifacts(Object.fromEntries(artifacts.map((item) => [item.artifact_id, {
      ...item, availability: "online", review_manifest: manifest("online", true, true), content: "# " + item.artifact_id,
    }])));
    renderWorkbench({ artifacts, onRequestedArtifactHandled: vi.fn() });
    expect(screen.getByLabelText("Delivery version")).toHaveValue(last.artifact_id);
    fireEvent.click(screen.getByRole("button", { name: "对照上一版" }));
    expect(screen.getByLabelText("Compare with")).toHaveValue(first.artifact_id);
    expect(await screen.findByRole("heading", { name: first.artifact_id })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "退出对照" }));
    expect(screen.getByLabelText("Delivery version")).toHaveValue(last.artifact_id);
    fireEvent.change(screen.getByLabelText("Delivery version"), { target: { value: first.artifact_id } });
    expect(screen.queryByRole("button", { name: "对照上一版" })).toBeNull();
  });

  it("binds the two read-only comparison receipts to their own frozen versions", async () => {
    const base = { ...artifact, task_id: "task-completed" };
    const next = { ...base, artifact_id: "report-2", worker_run_id: "run-2", agent_turn_id: "turn-2",
      generated_at: "2026-07-25T00:01:00Z", checksum: `sha256:${"b".repeat(64)}` };
    const online = { availability: "online" as const, review_manifest: manifest("online", true, true) };
    const audit = { schema_version: "gateway.delivery_review.v1", reviewer: "argus",
      expected_task_revision: 4, review_run_id: "argus-1", review_result_sha256: "c".repeat(64),
      recorded_at: "2026-07-25T00:02:00Z" };
    mockArtifacts({
      [base.artifact_id]: { ...base, ...online, content: "# First delivery" },
      [next.artifact_id]: { ...next, ...online, content: "# Revised delivery" },
    }, {
      [base.artifact_id]: { ...audit, artifact_id: base.artifact_id, worker_run_id: base.worker_run_id,
        artifact_sha256: base.checksum.slice(7), verdict: "rework_required",
        findings: [{ code: "coverage", summary: "Give the sample size." }] },
      [next.artifact_id]: { ...audit, artifact_id: next.artifact_id, worker_run_id: next.worker_run_id,
        artifact_sha256: next.checksum.slice(7), expected_task_revision: 6, review_run_id: "argus-2",
        verdict: "passed", findings: [] },
    });
    renderWorkbench({ artifacts: [base, next], onRequestedArtifactHandled: vi.fn() });
    fireEvent.change(screen.getByLabelText("Compare with"), { target: { value: base.artifact_id } });
    const left = within(screen.getByRole("region", { name: "Comparison version" }));
    const right = within(screen.getByRole("region", { name: "Selected version" }));
    expect(await left.findByText("Give the sample size.")).toBeInTheDocument();
    expect(await right.findByText("Argus review passed.")).toBeInTheDocument();
    expect(right.queryByText("Give the sample size.")).toBeNull();
    expect(left.queryByText("Argus review passed.")).toBeNull();
    expect(screen.queryByRole("button", { name: "Request changes for this artifact" })).toBeNull();
  });

  it("pairs only versions of the selected report in the same Task", async () => {
    const a = { ...artifact, task_id: "task", report_key: "A", label: "Report A" };
    const b1 = { ...a, artifact_id: "b1", report_key: "B", label: "Report B" };
    const b2 = { ...b1, artifact_id: "b2", worker_run_id: "run-2", agent_turn_id: "turn-2",
      generated_at: "2026-07-26T00:00:00Z" };
    const foreign = { ...b2, task_id: "another-task", artifact_id: "foreign" };
    const refs = [foreign, a, b1, b2];
    mockArtifacts(Object.fromEntries(refs.map((ref) => [ref.artifact_id, { ...ref, availability: "online",
      content: "# " + ref.artifact_id, review_manifest: manifest("online", true, true) }])));
    renderWorkbench({ artifacts: refs, onRequestedArtifactHandled: vi.fn() });
    const versions = () => within(screen.getByLabelText("Delivery version")).getAllByRole("option").map((option) => option.getAttribute("value"));
    expect(versions()).toEqual(["b1", "b2"]);
    fireEvent.change(screen.getByLabelText("Compare with"), { target: { value: "b1" } });
    expect(await within(screen.getByRole("region", {name: "Comparison version"})).findByRole("heading", {name:"b1"})).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Report series"), { target: { value: "A" } });
    expect(versions()).toEqual([a.artifact_id]);
    expect(screen.queryByLabelText("Compare with")).toBeNull();
    expect(await screen.findByRole("heading", {name:a.artifact_id})).toBeInTheDocument();
  });

  it("prefers a matching report series from the selected run and task", async () => {
    const b = { ...artifact, artifact_id: "b1", task_id: "task", report_key: "B" };
    const a = { ...b, artifact_id: "a1", report_key: "A" };
    const later = { ...b, artifact_id: "b2", worker_run_id: "run-2", agent_turn_id: "turn-2" };
    const foreign = { ...b, artifact_id: "foreign", task_id: "other-task" };
    const refs = [b, a, foreign, later];
    mockArtifacts(Object.fromEntries(refs.map((ref) => [ref.artifact_id, { ...ref, availability: "online",
      content: "# " + ref.artifact_id, review_manifest: manifest("online", true, true) }])));
    renderWorkbench({ artifacts: refs, focusedRunId: "run-1",
      preferredReportSeries: { taskID: "task", reportKey: "B" }, onRequestedArtifactHandled: vi.fn() });
    expect(screen.getByLabelText("Delivery version")).toHaveValue("b1");
    expect(await screen.findByRole("heading", { name: "b1" })).toBeInTheDocument();
    const comparison = within(screen.getByLabelText("Compare with"));
    expect(comparison.getAllByRole("option").map((option) => option.getAttribute("value"))).toEqual(["", "b2"]);
  });

  it("renders a checksum-reviewed Markdown report with provenance", async () => {
    mockArtifact({
      ...artifact,
      availability: "online",
      content: "## Result\n**Done**",
      download_url: "/api/v1/artifacts/artifact-1/content",
      review_manifest: manifest("online", true, true),
    });
    renderWorkbench({ artifacts: [artifact], onRequestedArtifactHandled: vi.fn() });
    expect(await screen.findByRole("heading", { name: "Result" })).toBeInTheDocument();
    expect(screen.getByText("Done")).toBeInTheDocument();
    expect(screen.getByText("run-1")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Download artifact" })).toHaveAttribute(
      "href", "/api/v1/artifacts/artifact-1/content",
    );
  });

  it("compares only frozen versions of the same Task and rejects mismatched provenance", async () => {
    const baseline = { ...artifact, task_id: "task-1" };
    const revised = {
      ...baseline, artifact_id: "artifact-2", worker_run_id: "run-2", agent_turn_id: "turn-2",
      generated_at: "2026-07-25T00:01:00Z", checksum: `sha256:${"b".repeat(64)}`,
    };
    const unrelated = { ...artifact, artifact_id: "artifact-3", task_id: "task-2" };
    const online = { availability: "online" as const, review_manifest: manifest("online", true, true) };
    mockArtifacts({
      [baseline.artifact_id]: { ...baseline, ...online, worker_run_id: "different-run", content: "# Incorrect baseline" },
      [revised.artifact_id]: { ...revised, ...online, content: "# Revised report" },
    });
    const openFeedback = vi.fn();
    renderWorkbench({
      artifacts: [unrelated, baseline, revised], onRequestedArtifactHandled: vi.fn(),
      canTargetRework: (current) => current.artifact_id === revised.artifact_id, onTargetRework: openFeedback,
    });

    const button = await screen.findByRole("button", { name: "Request changes for this artifact" });
    fireEvent.click(button);
    expect(openFeedback).toHaveBeenCalledWith(revised);
    const picker = screen.getByLabelText("Compare with");
    expect(within(picker).getAllByRole("option").map((option) => (option as HTMLOptionElement).value))
      .toEqual(["", baseline.artifact_id]);
    fireEvent.change(picker, { target: { value: baseline.artifact_id } });
    const comparison = screen.getByRole("region", { name: "Comparison version" });
    expect(await within(comparison).findByText("Artifact unavailable")).toBeInTheDocument();
    expect(within(comparison).queryByText("Incorrect baseline")).not.toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "Selected version" })).getByText("Revised report")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Delivery version"), { target: { value: baseline.artifact_id } });
    expect(screen.queryByRole("button", { name: "Request changes for this artifact" })).not.toBeInTheDocument();
  });

  it("rejects a snapshot whose View identity does not match the requested Artifact", async () => {
    const detail: ArtifactDetailData = {
      ...artifact,
      availability: "online",
      content: "# Must not render",
      review_manifest: manifest("online", true, false),
    };
    mockArtifactSnapshot({
      ...artifactSnapshot(detail),
      view_id: "artifact-other",
    });
    renderWorkbench({ artifacts: [artifact], onRequestedArtifactHandled: vi.fn() });

    expect(await screen.findByText("Artifact unavailable")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Must not render" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Download artifact" })).not.toBeInTheDocument();
  });

  it("rejects an Artifact detail without authoritative review metadata", async () => {
    mockArtifact({
      ...artifact,
      availability: "online",
      content: "# Must not render",
    });
    renderWorkbench({ artifacts: [artifact], onRequestedArtifactHandled: vi.fn() });

    expect(await screen.findByText("Artifact unavailable")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Must not render" })).not.toBeInTheDocument();
  });

  it("rejects an impossible online manifest that marks content non-renderable", async () => {
    mockArtifact({
      ...artifact,
      availability: "online",
      content: "# Must not render",
      download_url: "/api/v1/artifacts/artifact-1/content",
      review_manifest: manifest("online", false, true),
    });
    renderWorkbench({ artifacts: [artifact], onRequestedArtifactHandled: vi.fn() });

    expect(await screen.findByText("Artifact unavailable")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Must not render" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Download artifact" })).not.toBeInTheDocument();
  });

  it("rejects non-contract ActionRef metadata before rendering", async () => {
    const detail: ArtifactDetailData = {
      ...artifact,
      availability: "online",
      content: "# Reviewed",
      download_url: "/api/v1/artifacts/artifact-1/content",
      review_manifest: manifest("online", true, true),
    };
    mockArtifactSnapshot({
      ...artifactSnapshot(detail),
      available_actions: [{
        action: "artifact.download",
        target_id: "artifact-1",
        expected_revision: 1,
        metadata: { download_url: "/api/v1/artifacts/artifact-1/content" },
      }],
    });
    renderWorkbench({ artifacts: [artifact], onRequestedArtifactHandled: vi.fn() });

    expect(await screen.findByText("Artifact unavailable")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Reviewed" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Download artifact" })).not.toBeInTheDocument();
  });

  it("rejects a stale Artifact download revision before rendering actions", async () => {
    const detail: ArtifactDetailData = {
      ...artifact,
      availability: "online",
      content: "# Must not render",
      download_url: "/api/v1/artifacts/artifact-1/content",
      review_manifest: manifest("online", true, true),
    };
    mockArtifactSnapshot({
      ...artifactSnapshot(detail),
      available_actions: [{
        action: "artifact.download",
        target_id: "artifact-1",
        expected_revision: 2,
      }],
    });
    renderWorkbench({ artifacts: [artifact], onRequestedArtifactHandled: vi.fn() });

    expect(await screen.findByText("Artifact unavailable")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Must not render" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Download artifact" })).not.toBeInTheDocument();
  });

  it("rejects inconsistent availability and review outcomes", async () => {
    mockArtifact({
      ...artifact,
      availability: "online",
      content: "# Must not render",
      review_manifest: manifest("parse_failed", false, false),
    });
    renderWorkbench({ artifacts: [artifact], onRequestedArtifactHandled: vi.fn() });

    expect(await screen.findByText("Artifact unavailable")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Must not render" })).not.toBeInTheDocument();
  });

  it("rejects a projected Artifact download action for the wrong target", async () => {
    const detail: ArtifactDetailData = {
      ...artifact,
      availability: "online",
      content: "# Reviewed",
      download_url: "/api/v1/artifacts/artifact-1/content",
      review_manifest: manifest("online", true, true),
    };
    mockArtifactSnapshot({
      ...artifactSnapshot(detail),
      available_actions: [{
        action: "artifact.download",
        target_id: "artifact-other",
        expected_revision: 1,
      }],
    });
    renderWorkbench({ artifacts: [artifact], onRequestedArtifactHandled: vi.fn() });

    expect(await screen.findByText("Artifact unavailable")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Reviewed" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Download artifact" })).not.toBeInTheDocument();
  });

  it("rejects malformed or integrity-inconsistent Artifact authority", async () => {
    mockArtifactSnapshot({
      ...artifactSnapshot({
        ...artifact,
        availability: "checksum_failed",
        content: "# Forged content",
        download_url: "/api/v1/artifacts/artifact-1/content",
        review_manifest: manifest("checksum_failed", true, true),
      }),
      data: {
        ...artifact,
        size_bytes: "12",
        availability: "checksum_failed",
        content: "# Forged content",
        download_url: "/api/v1/artifacts/artifact-1/content",
        review_manifest: manifest("checksum_failed", true, true),
      },
    });
    renderWorkbench({ artifacts: [artifact], onRequestedArtifactHandled: vi.fn() });

    expect(await screen.findByText("Artifact unavailable")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Forged content" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Download artifact" })).not.toBeInTheDocument();
  });

  it("defaults to the newest artifact and selects the exact historical artifact requested by Timeline", async () => {
    const oldArtifact = {
      ...artifact,
      artifact_id: "artifact-old",
      generated_at: "2026-07-25T10:00:00Z",
    };
    const newArtifact = {
      ...artifact,
      artifact_id: "artifact-new",
      worker_run_id: "run-new",
      agent_turn_id: "turn-new",
      generated_at: "2026-07-25T11:00:00Z",
    };
    mockArtifacts({
      "artifact-old": {
        ...oldArtifact, availability: "online", content: "# Old delivery",
        review_manifest: manifest("online", true, true),
      },
      "artifact-new": {
        ...newArtifact, availability: "online", content: "# New delivery",
        review_manifest: manifest("online", true, true),
      },
    });
    const handled = vi.fn();
    const view = renderWorkbench({
      artifacts: [oldArtifact, newArtifact],
      onRequestedArtifactHandled: handled,
    });
    expect(await screen.findByRole("heading", { name: "New delivery" })).toBeInTheDocument();

    view.rerender(
      <ThemeProvider>
        <ArtifactWorkbench
          artifacts={[oldArtifact, newArtifact]}
          requestedArtifact="artifact-old"
          onRequestedArtifactHandled={handled}
        />
      </ThemeProvider>,
    );
    expect(await screen.findByRole("heading", { name: "Old delivery" })).toBeInTheDocument();
    expect(handled).toHaveBeenCalled();
  });

  it("uses authoritative Artifact details for Report, Diff, and Files instead of summary labels", async () => {
    const report = { ...artifact, artifact_id: "report-authoritative", label: "Summary report label" };
    const patch = {
      ...artifact,
      artifact_id: "patch-authoritative",
      type: "patch" as const,
      label: "Summary patch label",
    };
    mockArtifacts({
      [report.artifact_id]: {
        ...report,
        availability: "online",
        content: "# Authoritative report body",
        review_manifest: manifest("online", true, true),
      },
      [patch.artifact_id]: {
        ...patch,
        availability: "online",
        content: `diff --git a/server-owned.ts b/server-owned.ts
index 1111111..2222222 100644
--- a/server-owned.ts
+++ b/server-owned.ts
@@ -1 +1 @@
-export const owner = "summary";
+export const owner = "artifact";
`,
        review_manifest: {
          ...manifest("online", true, true),
          media_type: "text/x-diff",
        },
      },
    });
    renderWorkbench({ artifacts: [report, patch], onRequestedArtifactHandled: vi.fn() });

    expect(await screen.findByRole("heading", { name: "Authoritative report body" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Diff" }));
    await screen.findByText("1 files");
    expect(fileDiffRender.mock.lastCall?.[0].fileDiff?.name).toBe("server-owned.ts");
    expect(screen.getByLabelText("Changed files")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Files" }));
    expect(screen.getByText("server-owned.ts")).toBeInTheDocument();
  });

  it.each([
    { outcome: "empty", content: "", message: "No code changes." },
    // The server accepts the file headers, but the browser needs a hunk to render.
    { outcome: "online", content: "--- a/f\n+++ b/f\n", message: "Patch cannot be rendered" },
  ] as const)("keeps provenance for a verified $outcome patch without a file tree", async ({ outcome, content, message }) => {
    const patch = { ...artifact, type: "patch" as const, label: "Patch review", size_bytes: content.length };
    const url = "/api/v1/artifacts/artifact-1/content";
    mockArtifact({
      ...patch, availability: outcome, content, download_url: url,
      review_manifest: { ...manifest(outcome, outcome === "online", true, "text/x-diff"), content_size_bytes: patch.size_bytes },
    });
    renderWorkbench({ artifacts: [patch], onRequestedArtifactHandled: vi.fn() });

    expect(await screen.findByText(message)).toBeInTheDocument();
    const provenance = screen.getByText("产物溯源");
    fireEvent.click(provenance);
    const details = within(provenance.closest("details")!);
    for (const value of [patch.worker_run_id, patch.agent_turn_id, patch.checksum]) {
      expect(details.getByText(value)).toBeVisible();
    }
    expect(screen.getByRole("link", { name: "Download artifact" })).toHaveAttribute("href", url);
    expect(screen.queryByLabelText("Changed files")).not.toBeInTheDocument();
  });

  it("keeps long changed paths inspectable in the Files view", async () => {
    const longPath = "internal/workerruntime/application/continuation/reconciliation/worker_session_state.go";
    const patch = { ...artifact, type: "patch" as const, label: "Patch review" };
    mockArtifact({
      ...patch,
      availability: "online",
      content: `diff --git a/${longPath} b/${longPath}
index 1111111..2222222 100644
--- a/${longPath}
+++ b/${longPath}
@@ -1 +1 @@
-const oldValue = 1;
+const newValue = 2;
`,
      download_url: "/api/v1/artifacts/artifact-1/content",
      review_manifest: manifest("online", true, true, "text/x-diff"),
    });
    renderWorkbench({ artifacts: [patch], onRequestedArtifactHandled: vi.fn() });
    await screen.findByText("1 files");
    fireEvent.click(screen.getByRole("button", { name: "Files" }));
    expect(screen.getByText(longPath)).toBeInTheDocument();
  });

  it("renders FileDiff with the resolved explicit dark and light themes", async () => {
    const patch = mockRenderablePatch();
    renderThemeWorkbench(patch);

    fireEvent.click(screen.getByRole("radio", { name: "深色主题" }));
    await waitFor(() => expect(lastFileDiffTheme()).toBe("dark"));

    fireEvent.click(screen.getByRole("radio", { name: "浅色主题" }));
    await waitFor(() => expect(lastFileDiffTheme()).toBe("light"));

    fireEvent.click(screen.getByRole("radio", { name: "深色主题" }));
    await waitFor(() => expect(lastFileDiffTheme()).toBe("dark"));
  });

  it("rerenders FileDiff when a system-dark preference changes", async () => {
    const { listeners, mediaQuery } = installMediaQuery(true);
    const patch = mockRenderablePatch();
    renderThemeWorkbench(patch);
    fireEvent.click(screen.getByRole("radio", { name: "跟随系统主题" }));

    await waitFor(() => expect(lastFileDiffTheme()).toBe("dark"));
    const rendersBeforeChange = fileDiffRender.mock.calls.length;

    act(() => {
      mediaQuery.matches = false;
      for (const listener of listeners) {
        listener({ matches: false } as MediaQueryListEvent);
      }
    });
    await waitFor(() => {
      expect(fileDiffRender.mock.calls.length).toBeGreaterThan(rendersBeforeChange);
      expect(lastFileDiffTheme()).toBe("light");
    });
  });

  for (const [outcome, title, download] of [
    ["binary", "Binary artifact", true],
    ["oversized", "Artifact is too large to render", true],
    ["parse_failed", "Patch cannot be parsed", true],
    ["missing", "Artifact content missing", false],
    ["checksum_failed", "Checksum verification failed", false],
  ] as Array<[ArtifactReviewOutcome, string, boolean]>) {
    it(`gates ${outcome} rendering and download truthfully`, async () => {
      const patch = { ...artifact, type: "patch" as const, label: "Patch review" };
      mockArtifact({
        ...patch, availability: outcome, content: "",
        download_url: download ? "/api/v1/artifacts/artifact-1/content" : undefined,
        review_manifest: manifest(outcome, false, download, "text/x-diff"),
      });
      renderWorkbench({ artifacts: [patch], onRequestedArtifactHandled: vi.fn() });
      expect(await screen.findByText(title)).toBeInTheDocument();
      expect(screen.getByText("产物溯源")).toBeInTheDocument();
      expect(screen.queryByLabelText("Changed files")).not.toBeInTheDocument();
      if (download) {
        expect(screen.getByRole("link", { name: "Download artifact" })).toBeInTheDocument();
      } else {
        expect(screen.queryByRole("link", { name: "Download artifact" })).not.toBeInTheDocument();
      }
    });
  }
});

function manifest(
  outcome: ArtifactReviewOutcome,
  renderable: boolean,
  downloadAllowed: boolean,
  mediaType = "text/markdown",
) {
  return {
    schema_version: "artifact.review_manifest.v1" as const,
    outcome, renderable, download_allowed: downloadAllowed,
    media_type: mediaType, content_size_bytes: 12, diagnostics: [],
  };
}

function mockArtifact(detail: ArtifactDetailData) {
  mockArtifacts({ [detail.artifact_id]: detail });
}

function mockArtifacts(details: Record<string, ArtifactDetailData>, receipts: Record<string, unknown> = {}) {
  vi.stubGlobal("fetch", vi.fn().mockImplementation((input: RequestInfo | URL) => {
    const review = String(input).match(/^\/api\/v1\/tasks\/([^/]+)\/artifacts\/([^/]+)\/(?:delivery|patch)-review$/);
    if (review) {
      const id = decodeURIComponent(review[2]);
      const receipt = details[id]?.task_id === decodeURIComponent(review[1]) ? receipts[id] : undefined;
      return Promise.resolve(receipt ? Response.json(receipt) : Response.json({ code: "target_unavailable" }, { status: 404 }));
    }
    const artifactID = decodeURIComponent(String(input).split("/").pop() ?? "");
    const detail = details[artifactID];
    const snapshot = artifactSnapshot(detail, artifactID);
    return Promise.resolve(new Response(JSON.stringify(snapshot), {
      status: detail ? 200 : 404, headers: { "Content-Type": "application/json" },
    }));
  }));
}

function mockArtifactSnapshot(snapshot: unknown) {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify(snapshot), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  })));
}

function artifactSnapshot(
  detail: ArtifactDetailData,
  artifactID = detail.artifact_id,
): ProjectionSnapshot<ArtifactDetailData> {
  const projectedDetail = detail.review_manifest?.download_allowed && !detail.download_url
    ? { ...detail, download_url: `/api/v1/artifacts/${encodeURIComponent(artifactID)}/content` }
    : detail;
  return {
    schema_version: "frontier.projection_snapshot.v1",
    tenant_id: "tenant-local", view_type: "artifact_detail", view_id: artifactID,
    view_epoch: 1, view_cursor: 1, projection_version: 1,
    query_fingerprint: "test", generated_at: "2026-07-25T00:00:00Z",
    data: projectedDetail,
    available_actions: projectedDetail.download_url && projectedDetail.review_manifest?.download_allowed ? [{
      action: "artifact.download",
      target_id: artifactID,
      expected_revision: 1,
    }] : [],
    related_refs: [],
  };
}

function installMediaQuery(matches: boolean) {
  const listeners = new Set<(event: MediaQueryListEvent) => void>();
  const mediaQuery = {
    matches,
    addEventListener: vi.fn((type: string, listener: EventListenerOrEventListenerObject) => {
      if (type === "change" && typeof listener === "function") {
        listeners.add(listener as (event: MediaQueryListEvent) => void);
      }
    }),
    removeEventListener: vi.fn((type: string, listener: EventListenerOrEventListenerObject) => {
      if (type === "change" && typeof listener === "function") {
        listeners.delete(listener as (event: MediaQueryListEvent) => void);
      }
    }),
  };
  vi.stubGlobal("matchMedia", vi.fn(() => mediaQuery));
  return { listeners, mediaQuery };
}

function mockRenderablePatch() {
  const patch = { ...artifact, type: "patch" as const, label: "Patch review" };
  mockArtifact({
    ...patch,
    availability: "online",
    content: `diff --git a/example.ts b/example.ts
index 1111111..2222222 100644
--- a/example.ts
+++ b/example.ts
@@ -1 +1 @@
-const oldValue = 1;
+const newValue = 2;
`,
    review_manifest: manifest("online", true, true, "text/x-diff"),
  });
  return patch;
}

function renderWorkbench(props: ComponentProps<typeof ArtifactWorkbench>) {
  return render(
    <ThemeProvider>
      <ArtifactWorkbench {...props} />
    </ThemeProvider>,
  );
}

function renderThemeWorkbench(patch: ArtifactSummary) {
  return render(
    <ThemeProvider>
      <ThemeControls />
      <ArtifactWorkbench artifacts={[patch]} onRequestedArtifactHandled={vi.fn()} />
    </ThemeProvider>,
  );
}

function lastFileDiffTheme() {
  return fileDiffRender.mock.lastCall?.[0].options?.themeType;
}
