import {
  AlertCircle,
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  Code2,
  Download,
  FileText,
  FolderTree,
  GitCompareArrows,
  LoaderCircle,
  MessageSquareDiff,
  WrapText,
} from "lucide-react";
import { FileDiff } from "@pierre/diffs/react";
import { parseDiffFromFile } from "@pierre/diffs";
import { FileTree as PierreFileTree } from "@pierre/trees/react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { ArtifactSummary } from "../../../api/contracts";
import { ReportMarkdown } from "../../../components/SafeMarkdown";
import {
  isArtifactDownloadAuthorized,
  type ReadonlyArtifactDetailData,
} from "../../../projections/artifactAuthority";
import { loadArtifactPreview, type ArtifactPreview } from "../../../projections/artifactPreview";
import { productionViews } from "../../../projections/productionViewRegistry";
import { useTheme, type ResolvedTheme } from "../../../providers/ThemeProvider";
import { DeliveryReviewFeedback } from "../DeliveryReviewFeedback";
import { chronological, seriesKey } from "./artifactSeries";
import { createArtifactTree } from "./ArtifactTreeAdapter";
import type { FindingTarget, PatchReview } from "../PatchReview";
import { FindingNote, FindingControls, type FindingFocus, type FindingRework } from "./FindingControls";
import { findPatchLine, parsePatchReview, type PatchReviewModel } from "./PatchReviewAdapter";

type WorkbenchTab = "report" | "diff" | "files";

export function ArtifactWorkbench({
  artifacts,
  focusedRunId,
  preferredReportSeries,
  requestedArtifact,
  onRequestedArtifactHandled,
  canTargetRework,
  onTargetRework,
  onSelectionChange,
}: {
  artifacts: ArtifactSummary[];
  focusedRunId?: string;
  preferredReportSeries?: { taskID: string; reportKey: string };
  requestedArtifact?: string;
  onRequestedArtifactHandled: () => void;
  canTargetRework?: (artifact: ArtifactSummary, revision?: number) => boolean;
  onTargetRework?: (artifact: ArtifactSummary, target?: FindingTarget) => void;
  onSelectionChange?: (artifact?: ArtifactSummary) => void;
}) {
  const { resolvedTheme } = useTheme();
  const [selectedArtifactIDs, setSelectedArtifactIDs] = useState<Partial<Record<ArtifactSummary["type"], string>>>({});
  const ordered = useMemo(() => chronological(artifacts), [artifacts]);
  const inRound = focusedRunId ? ordered.filter((item) => item.worker_run_id === focusedRunId) : ordered;
  const matchingReports = preferredReportSeries
    ? inRound.filter((item) => item.task_id === preferredReportSeries.taskID && item.report_key === preferredReportSeries.reportKey)
    : [];
  const report = artifacts.find((item) => item.type === "report" && item.artifact_id === selectedArtifactIDs.report) ??
    artifactForType(matchingReports, "report") ?? artifactForType(inRound, "report");
  const patch = artifacts.find((item) => item.type === "patch" && item.artifact_id === selectedArtifactIDs.patch) ??
    artifactForType(inRound, "patch");
  const [selectedTab, setTab] = useState<WorkbenchTab>();
  const tab = selectedTab ?? (report ? "report" : "diff");
  const [comparisonID, setComparisonID] = useState<string>();
  const [comparisonLayout, setComparisonLayout] = useState<"auto" | "split" | "inline">("auto");
  const artifact = tab === "report" ? report : patch;
  const reportSeries = new Map<string, ArtifactSummary>();
  for (const item of ordered) {
    if (report?.task_id && item.task_id === report.task_id && item.type === "report") {
      reportSeries.set(item.report_key ?? "", item);
    }
  }
  const versions = artifact?.task_id
    ? ordered.filter((candidate) => seriesKey(candidate) === seriesKey(artifact))
    : [];
  const position = artifact ? versions.indexOf(artifact) : -1;
  const previous = position > 0 ? versions[position - 1] : undefined;
  const comparison = versions.find((version) => version.artifact_id === comparisonID && version.artifact_id !== artifact?.artifact_id);
  const view = useArtifactSnapshot(artifact);
  const baseView = useArtifactSnapshot(comparison);
  const selectArtifact = (selected: ArtifactSummary) => {
    onSelectionChange?.(selected);
    setSelectedArtifactIDs((current) => ({ ...current, [selected.type]: selected.artifact_id }));
    setComparisonID(undefined);
  };
  const changeTab = (next: WorkbenchTab) => {
    onSelectionChange?.(next === "report" ? report : patch);
    setTab(next);
  };

  useEffect(() => onSelectionChange?.(artifact), [artifact, onSelectionChange]);

  useEffect(() => {
    if (!requestedArtifact) return;
    const selected = artifacts.find((candidate) => candidate.artifact_id === requestedArtifact);
    if (selected) {
      setSelectedArtifactIDs((current) => ({ ...current, [selected.type]: selected.artifact_id }));
      setComparisonID(undefined);
      setTab(selected.type === "report" ? "report" : "diff");
    }
    onRequestedArtifactHandled();
  }, [artifacts, onRequestedArtifactHandled, requestedArtifact]);

  const selectedSnapshot = view?.preview;
  const downloadURL = selectedSnapshot
    && isArtifactDownloadAuthorized(selectedSnapshot.data, selectedSnapshot.availableActions)
    ? selectedSnapshot.data.download_url
    : undefined;
  const canTarget = Boolean(artifact && downloadURL && canTargetRework?.(artifact));
  const before = baseView?.preview?.data;
  const after = view?.preview?.data;
  const canCompareChanges = canDiff(before) && canDiff(after);
  const preview = (snapshot: PreviewState | undefined, primary: boolean) =>
    <ArtifactPreviewContent key={snapshot?.artifactID} view={snapshot} tab={tab} resolvedTheme={resolvedTheme}
      comparing={Boolean(comparison)}
      openDiff={() => {
        setTab("diff");
        if (comparison) setComparisonLayout("split");
      }}
      rework={primary && artifact && canTarget && onTargetRework ? {
        allowed: (revision) => Boolean(canTargetRework?.(artifact, revision)),
        request: (target) => onTargetRework(artifact, target),
      } : undefined} />;
  return <section className="artifact-workbench" aria-label="Artifact workbench">
    <header className="workbench-header">
      <strong>Deliverables</strong>
      <nav className="workbench-tabs" aria-label="Artifact views">
        <Tab selected={tab === "report"} disabled={!report} onClick={() => changeTab("report")} icon={<FileText size={15} />} label="Report" />
        <Tab selected={tab === "diff"} disabled={!patch} onClick={() => changeTab("diff")} icon={<Code2 size={15} />} label="Diff" />
        <Tab selected={tab === "files"} disabled={!patch} onClick={() => changeTab("files")} icon={<FolderTree size={15} />} label="Files" />
      </nav>
      {artifact ? <span className="workbench-name" title={artifact.label}>{artifact.label}</span> : null}
      {downloadURL ?
        <a className="icon-button" href={downloadURL} download title="下载产物" aria-label="Download artifact">
          <Download size={16} />
        </a> : null}
    </header>
    {artifact && versions.length > 0 ? <div className="artifact-version-bar">
      {tab === "report" && (reportSeries.size > 1 || report?.report_key) ? <label className="series-picker">报告
        <select aria-label="Report series" value={artifact.report_key ?? ""} onChange={(event) => {
          const selected = reportSeries.get(event.target.value);
          if (selected) selectArtifact(selected);
        }}>
          {Array.from(reportSeries, ([key, item]) => <option key={key} value={key}>{item.label}</option>)}
        </select>
      </label> : null}
      <label className="version-picker">版本
        <select aria-label="Delivery version" value={artifact.artifact_id} onChange={(event) => {
          const selected = versions.find((version) => version.artifact_id === event.target.value);
          if (selected) selectArtifact(selected);
        }}>
          {versions.map((version, index) => <option key={version.artifact_id} value={version.artifact_id}>
            第 {index + 1} 版{version.generated_at ? " · " + new Date(version.generated_at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false }) : ""}
          </option>)}
        </select>
      </label>
      {versions.length > 1 ? <label className="comparison-picker"><span><GitCompareArrows size={15} /> 对照</span>
        <select aria-label="Compare with" value={comparison?.artifact_id ?? ""} onChange={(event) => setComparisonID(event.target.value || undefined)}>
          <option value="">不对照</option>
          {versions.map((version, index) => version.artifact_id !== artifact.artifact_id ?
            <option key={version.artifact_id} value={version.artifact_id}>第 {index + 1} 版</option> : null)}
        </select>
      </label> : null}
      {previous || comparison ? <button className="compare-previous" type="button"
        onClick={() => setComparisonID(comparison ? undefined : previous?.artifact_id)}>
        {comparison ? "退出对照" : "对照上一版"}
      </button> : null}
      {canTarget ? <button type="button" className="target-version" aria-label="Request changes for this artifact"
        onClick={() => onTargetRework?.(artifact)}>
        <MessageSquareDiff aria-hidden="true" size={15} /> 定向返工
      </button> : null}
    </div> : null}
    <div className="workbench-body">
      {!artifact ? <WorkbenchMessage title="No artifact" message="This stage has not published this artifact type." /> :
        comparison ? <section className="artifact-comparison" aria-label={tab === "report" ? "Report version comparison" : "Patch version comparison"}
          data-mode={canCompareChanges ? comparisonLayout : "split"}>
          <header className="studio-compare-header">
            <strong>版本对照</strong>
            {canCompareChanges ? <div className="segmented-control" aria-label="Version comparison layout">
              <button type="button" className={comparisonLayout === "split" ? "selected" : ""} onClick={() => setComparisonLayout("split")}>并排预览</button>
              <button type="button" className={comparisonLayout === "inline" ? "selected" : ""} onClick={() => setComparisonLayout("inline")}>行内差异</button>
            </div> : null}
          </header>
          <div className="artifact-comparison-grid">
            <section aria-label="Comparison version">
              <h3>Base · Version {versions.indexOf(comparison) + 1}</h3>
              {preview(baseView, false)}
            </section>
            <section aria-label="Selected version">
              <h3>Current · Version {versions.indexOf(artifact) + 1}</h3>
              {preview(view, true)}
            </section>
          </div>
          {canCompareChanges ? <div className="studio-compare-inline">
            <FrozenTextDiff before={before} after={after} theme={resolvedTheme} />
          </div> : null}
        </section> : preview(view, true)}
    </div>
  </section>;
}

function canDiff(artifact?: ReadonlyArtifactDetailData): artifact is ReadonlyArtifactDetailData {
  return artifact?.review_manifest?.renderable === true || (artifact?.type === "patch" && artifact.review_manifest?.outcome === "empty");
}

function FrozenTextDiff({ before, after, theme }: {
  before: ReadonlyArtifactDetailData; after: ReadonlyArtifactDetailData; theme: ResolvedTheme;
}) {
  const diff = useMemo(() => {
    try {
      if (before.content.length + after.content.length > 256_000 ||
          before.content.split("\n").length + after.content.split("\n").length > 2_000) return undefined;
      const name = after.type === "report" ? "report.md" : "changes.patch";
      return parseDiffFromFile(
        { name, contents: before.content, cacheKey: before.checksum },
        { name, contents: after.content, cacheKey: after.checksum },
      );
    } catch {
      return undefined;
    }
  }, [before, after]);
  if (before.content === after.content) return <p className="studio-diff-empty">两版正文一致。</p>;
  if (!diff) return <WorkbenchMessage title="Version diff unavailable" message="Both frozen versions are available in the parallel preview." />;
  return <FileDiff fileDiff={diff} disableWorkerPool options={{
    diffStyle: "unified", overflow: "wrap", lineDiffType: "word", themeType: theme,
  }} />;
}

type PreviewState = { artifactID: string; checksum: string; preview?: ArtifactPreview; error?: string };

function useArtifactSnapshot(artifact?: ArtifactSummary): PreviewState | undefined {
  const { artifact_id: artifactID, checksum, task_id: taskID, report_key: reportKey, type, worker_run_id: runID, agent_turn_id: turnID } = artifact ?? {};
  const [state, setState] = useState<PreviewState>();
  useEffect(() => {
    if (!artifactID || !checksum) return;
    const controller = new AbortController();
    void loadArtifactPreview(productionViews.artifact(artifactID), { signal: controller.signal }).then((outcome) => {
      if (controller.signal.aborted) return;
      if (outcome.kind !== "available") throw new Error("Artifact review is unavailable.");
      const { data } = outcome.preview;
      if (data.checksum !== checksum || (taskID && data.task_id !== taskID) || data.type !== type || data.report_key !== reportKey ||
          data.worker_run_id !== runID || data.agent_turn_id !== turnID) {
        throw new Error("The Artifact metadata no longer matches this delivery.");
      }
      setState({ artifactID, checksum, preview: outcome.preview });
    }).catch((cause: unknown) => {
      if (controller.signal.aborted) return;
      setState({ artifactID, checksum, error: cause instanceof Error ? cause.message : "Artifact review is unavailable." });
    });
    return () => controller.abort();
  }, [artifactID, checksum, runID, taskID, turnID, type, reportKey]);
  if (state?.artifactID !== artifactID || state?.checksum !== checksum) return undefined;
  if (state?.preview && ((taskID && state.preview.data.task_id !== taskID) || state.preview.data.type !== type || state.preview.data.report_key !== reportKey ||
      state.preview.data.worker_run_id !== runID || state.preview.data.agent_turn_id !== turnID)) return undefined;
  return state;
}

type PatchTools = {
  comparing: boolean;
  openDiff: () => void;
  rework?: FindingRework;
};

function versionBody(comparing: boolean, body: ReactNode) {
  return comparing ? <div className="studio-version-body">{body}</div> : body;
}

function ArtifactPreviewContent({ view, tab, resolvedTheme, ...tools }: PatchTools & {
  view?: PreviewState;
  tab: WorkbenchTab;
  resolvedTheme: ResolvedTheme;
}) {
  const artifact = view?.preview?.data;
  const patch = useMemo(() => {
    if (artifact?.type !== "patch" || artifact.review_manifest?.outcome !== "online" || !artifact.review_manifest.renderable) return;
    try {
      return parsePatchReview(artifact.content);
    } catch {
      return undefined;
    }
  }, [artifact]);
  if (artifact && patch) {
    return <ParsedPatchSurface review={patch} tab={tab} artifact={artifact} resolvedTheme={resolvedTheme} {...tools} />;
  }
  const body = view?.error ? <WorkbenchMessage tone="danger" title="Artifact unavailable" message={view.error} /> :
    artifact ? <ArtifactSurface artifact={artifact} /> : <WorkbenchLoading />;
  return <><DeliveryReviewFeedback artifact={artifact} />{versionBody(tools.comparing, body)}</>;
}

function artifactForType(
  artifacts: ArtifactSummary[],
  type: ArtifactSummary["type"],
): ArtifactSummary | undefined {
  return artifacts.filter((artifact) => artifact.type === type).at(-1);
}

function ArtifactSurface({ artifact }: { artifact: ReadonlyArtifactDetailData }) {
  const manifest = artifact.review_manifest;
  if (!manifest) {
    return <WorkbenchMessage tone="danger" title="Artifact unavailable" message="Authoritative review metadata is missing." />;
  }
  let content;
  if (manifest.outcome === "empty" && artifact.type === "patch") {
    content = <div className="empty-patch"><CheckCircle2 size={24} /><strong>No code changes.</strong><p>The Worker published a verified zero-byte patch.</p></div>;
  } else if (manifest.outcome !== "online" || !manifest.renderable) {
    content = <WorkbenchFallback artifact={artifact} />;
  } else if (artifact.type === "report") {
    return <ReportDocument key={artifact.artifact_id} artifact={artifact} />;
  } else {
    content = <WorkbenchMessage tone="warning" title="Patch cannot be rendered" message="The verified Artifact is available to download, but its diff format could not be parsed." />;
  }
  return <><ArtifactProvenance artifact={artifact} />{content}</>;
}

function ReportDocument({ artifact }: { artifact: ReadonlyArtifactDetailData }) {
  const { content } = artifact;
  const tools = useRef<HTMLDivElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const [headings, setHeadings] = useState<HTMLHeadingElement[]>([]);
  useEffect(() => setHeadings(Array.from(body.current?.querySelectorAll<HTMLHeadingElement>("h2, h3") ?? [])), [content]);

  function focusSection(heading: HTMLHeadingElement) {
    heading.tabIndex = -1;
    heading.focus({ preventScroll: true });
    // Centering leaves room for the first result below the heading.
    const center = () => heading.scrollIntoView({ block: "center", inline: "nearest", behavior: "instant" });
    center();
    const toolbar = tools.current;
    const provenance = toolbar?.querySelector<HTMLDetailsElement>("details[open]");
    if (toolbar && provenance && toolbar.getBoundingClientRect().bottom > heading.getBoundingClientRect().top) {
      provenance.open = false;
      center();
    }
  }

  return <div className="report-surface">
    <div className="studio-report-tools" ref={tools}>
      <ArtifactProvenance artifact={artifact} />
      {headings.length ? <nav className="studio-report-outline" aria-label="报告目录">
        {headings.map((heading, index) => <button type="button" key={index} onClick={() => focusSection(heading)}>
          {heading.textContent}
        </button>)}
      </nav> : null}
    </div>
    {artifact.review_manifest?.diagnostics.map((diagnostic) =>
      <WorkbenchMessage key={diagnostic.code} tone="warning" title="Runtime diagnostic" message={diagnostic.message} />)}
    <div ref={body}><ReportMarkdown>{content}</ReportMarkdown></div>
  </div>;
}

function ParsedPatchSurface({ review, tab, artifact, resolvedTheme, comparing, openDiff, rework }: PatchTools & {
  review: PatchReviewModel;
  tab: WorkbenchTab;
  artifact: ReadonlyArtifactDetailData;
  resolvedTheme: ResolvedTheme;
}) {
  const [position, setPosition] = useState<{ path: string; hunk: number; focus?: FindingFocus }>({
    path: review.files[0]?.path, hunk: 0,
  });
  const { path: selectedPath, hunk: hunkIndex, focus } = position;
  const selectFile = (path: string) => setPosition({ path, hunk: 0 });
  const selectHunk = (hunk: number) => setPosition({ path: selectedPath, hunk });
  const [layout, setLayout] = useState<"unified" | "split">("unified");
  const [wrap, setWrap] = useState(true);
  const selected = review.files.find((file) => file.path === selectedPath) ?? review.files[0];
  const tree = useMemo(
    () => createArtifactTree(review.files, selectedPath, selectFile),
    [artifact.artifact_id, review.files, selectedPath],
  );
  useEffect(() => () => tree.cleanUp(), [tree]);
  const hunk = selected?.diff.hunks[hunkIndex];
  const selectedLines = hunk ? {
    start: Math.max(1, hunk.additionStart),
    end: Math.max(1, hunk.additionStart + Math.max(0, hunk.additionCount - 1)),
    side: "additions" as const,
  } : null;

  const controls = (receipt: PatchReview, index: number) => {
    const line = findPatchLine(review, receipt.findings[index]);
    return <FindingControls receipt={receipt} index={index} rework={rework} locate={line ? () => {
      openDiff();
      setPosition({ path: line.path, hunk: line.hunk, focus: { receipt, index, line } });
    } : undefined} />;
  };

  return <DeliveryReviewFeedback artifact={artifact} actions={controls}>{(receipt) => {
    const active = focus && focus.receipt === receipt ? focus.line : undefined;
    const annotations = receipt?.findings.flatMap((finding, index) => {
      const line = findPatchLine(review, finding);
      return line?.path === selected.path ? [{ side: line.side, lineNumber: line.line, metadata: index }] : [];
    });
    return versionBody(comparing, <div className={`patch-surface patch-tab-${tab}`}>
      <ArtifactProvenance artifact={artifact} />
      <div className="patch-summary">
        <span>{review.files.length} files</span><span className="stat-add">+{review.additions}</span><span className="stat-del">-{review.deletions}</span>
        <span>{review.hunkCount} hunks</span>
      </div>
      <div className="patch-review-grid">
        <aside className="file-tree-pane">
          <PierreFileTree model={tree} aria-label="Changed files" />
        </aside>
        <section aria-label="Patch diff" className="diff-pane">
          {tab === "files" ? <FileInventory review={review} selectedPath={selected.path} onSelect={selectFile} /> : <>
            <div className="diff-toolbar">
              <div className="segmented-control" aria-label="Diff layout">
                <button className={layout === "unified" ? "selected" : ""} onClick={() => setLayout("unified")}>Unified</button>
                <button className={layout === "split" ? "selected" : ""} onClick={() => setLayout("split")}>Split</button>
              </div>
              <button className={`icon-button ${wrap ? "selected" : ""}`} onClick={() => setWrap((value) => !value)} title="Toggle line wrapping" aria-label="Toggle line wrapping"><WrapText size={16} /></button>
              <div className="hunk-nav">
                <button className="icon-button" disabled={hunkIndex === 0} onClick={() => selectHunk(hunkIndex - 1)} title="Previous hunk" aria-label="Previous hunk"><ChevronLeft size={15} /></button>
                <span>Hunk {selected.diff.hunks.length ? hunkIndex + 1 : 0}/{selected.diff.hunks.length}</span>
                <button className="icon-button" disabled={hunkIndex >= selected.diff.hunks.length - 1} onClick={() => selectHunk(hunkIndex + 1)} title="Next hunk" aria-label="Next hunk"><ChevronRight size={15} /></button>
              </div>
            </div>
            <FileDiff
              key={`${selected.id}-${layout}-${wrap}-${resolvedTheme}`}
              fileDiff={selected.diff}
              disableWorkerPool
              selectedLines={active ? { start: active.line, end: active.line, side: active.side } : selectedLines}
              lineAnnotations={annotations}
              renderAnnotation={({ metadata }) => receipt && <FindingNote receipt={receipt} index={metadata}
                focus={focus} rework={rework} />}
              options={{
                diffStyle: layout,
                overflow: wrap ? "wrap" : "scroll",
                hunkSeparators: "line-info",
                lineDiffType: "word",
                themeType: resolvedTheme,
                stickyHeader: true,
              }}
            />
          </>}
        </section>
      </div>
    </div>);
  }}</DeliveryReviewFeedback>;
}

function FileInventory({ review, selectedPath, onSelect }: { review: PatchReviewModel; selectedPath: string; onSelect: (path: string) => void }) {
  return <div className="file-inventory">{review.files.map((file) =>
    <button key={file.id} className={file.path === selectedPath ? "selected" : ""} onClick={() => onSelect(file.path)}>
      <span><strong>{file.path}</strong><small>{file.status}{file.previousPath ? ` from ${file.previousPath}` : ""}</small></span>
      <span><i>+{file.additions}</i><b>-{file.deletions}</b></span>
    </button>)}</div>;
}

function ArtifactProvenance({ artifact }: { artifact: ReadonlyArtifactDetailData }) {
  return <details className="studio-provenance"><summary>产物溯源</summary><div className="workbench-provenance">
    <span>{artifact.worker_run_id}</span><span>{artifact.agent_turn_id}</span>
    {artifact.generated_at ? <time>{new Date(artifact.generated_at).toLocaleString()}</time> : null}
    <span title={artifact.checksum}>{artifact.checksum}</span>
  </div></details>;
}

function WorkbenchFallback({ artifact }: { artifact: ReadonlyArtifactDetailData }) {
  const outcome = artifact.review_manifest?.outcome ?? artifact.availability;
  const messages: Record<string, [string, string]> = {
    binary: ["Binary artifact", "Verified binary content cannot be rendered in the browser."],
    oversized: ["Artifact is too large to render", "The checksum is verified; download the Artifact for local review."],
    parse_failed: ["Patch cannot be parsed", "The checksum is verified, but this content is not a supported unified diff."],
    missing: ["Artifact content missing", "Metadata and provenance remain available, but the stored object cannot be read."],
    checksum_failed: ["Checksum verification failed", "Rendering and download are disabled because the stored bytes do not match the ArtifactRef."],
  };
  const [title, message] = messages[outcome] ?? ["Artifact cannot be rendered", "Review metadata and diagnostics for details."];
  return <WorkbenchMessage tone={outcome === "checksum_failed" ? "danger" : "warning"} title={title} message={message} />;
}

function WorkbenchMessage({ tone = "neutral", title, message }: { tone?: "neutral" | "warning" | "danger"; title: string; message: string }) {
  return <div className={`workbench-message workbench-${tone}`} role={tone === "danger" ? "alert" : "status"}>
    <AlertCircle size={18} /><div><strong>{title}</strong><p>{message}</p></div>
  </div>;
}

function WorkbenchLoading() {
  return <div className="workbench-loading" role="status"><LoaderCircle className="spin" size={18} /> Loading artifact…</div>;
}

function Tab({ selected, disabled, onClick, icon, label }: { selected: boolean; disabled: boolean; onClick: () => void; icon: React.ReactNode; label: string }) {
  return <button aria-pressed={selected} className={selected ? "selected" : ""} disabled={disabled} onClick={onClick}>{icon}<span>{label}</span></button>;
}
