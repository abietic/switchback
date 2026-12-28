import {
  AlertCircle,
  Bot,
  CheckCircle2,
  ChevronDown,
  Clock3,
  FileText,
  GitBranch,
  LoaderCircle,
  List,
  MessageSquareText,
  Radio,
  Terminal,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type {
  ArtifactSummary,
  DisplayPart,
  TransientDisplayDelta,
  WorkerTimelinePage,
  WorkerTimelineTurn,
} from "../../api/contracts";
import { readReworkTarget } from "../../api/contracts";
import { SafeMarkdown } from "../../components/SafeMarkdown";

export function WorkerTimeline({
  workerSessionId,
  initialGroups,
  artifacts,
  initialCursor,
  initialHasMore,
  transient,
  onArtifact,
  navigationHost,
  onRound,
}: {
  workerSessionId: string;
  initialGroups: WorkerTimelineTurn[];
  artifacts?: ArtifactSummary[];
  initialCursor?: string;
  initialHasMore: boolean;
  transient: TransientDisplayDelta[];
  onArtifact: (artifactId: string) => void;
  navigationHost?: HTMLElement | null;
  onRound?: (round?: Pick<WorkerTimelineTurn, "worker_run_id" | "agent_turn_id">) => void;
}) {
  const latest = useMemo<WorkerTimelinePage>(() => ({
    turns: initialGroups, next_cursor: initialCursor, has_more: initialHasMore,
  }), [initialCursor, initialGroups, initialHasMore]);
  const artifactIndex = useMemo(() => new Map(artifacts?.map((artifact) => [artifact.artifact_id, artifact])), [artifacts]);
  const [history, setHistory] = useState({ latest, page: latest });
  const page = history.latest === latest ? history.page : extendHistory(history.page, latest);
  if (history.latest !== latest) setHistory({ latest, page });

  const [pendingCursor, setPendingCursor] = useState<string>();
  const [loadError, setLoadError] = useState<{ cursor: string; message: string }>();
  const [focusedRun, setFocusedRun] = useState<string>();
  const pending = useRef<{ cursor: string; controller: AbortController }>(null);
  const { next_cursor: cursor, has_more: hasMore } = page;
  const ordered = useMemo(() => [...page.turns].reverse(), [page.turns]);
  const grouped = new Map<string, WorkerTimelineTurn>();
  for (const turn of ordered) grouped.set(turn.worker_run_id, turn);
  // Until the oldest page is loaded we cannot assign stable round numbers.
  const roundNumbers = new Map<string, number>();
  if (!hasMore) {
    for (const run of grouped.keys()) roundNumbers.set(run, roundNumbers.size + 1);
  }
  const focused = focusedRun !== undefined && grouped.has(focusedRun);
  const visible = focused ? ordered.filter((turn) => turn.worker_run_id === focusedRun) : ordered;
  const displayedStreams = new Set(visible.map((turn) => turn.display_stream_id));
  const settledStreams = new Set(page.turns.filter((turn) => turn.terminal_at ||
    ["completed", "failed", "cancelled", "timed_out"].includes(turn.status))
    .map((turn) => turn.display_stream_id));
  const liveParts = transient.filter((part) => !settledStreams.has(part.display_stream_id) &&
    (!focused || displayedStreams.has(part.display_stream_id)));

  useEffect(() => {
    if (pending.current?.cursor !== cursor) pending.current?.controller.abort();
  }, [cursor]);
  useEffect(() => () => {
    const request = pending.current;
    pending.current = null;
    request?.controller.abort();
  }, []);

  const loadOlder = async () => {
    if (!cursor || pending.current?.cursor === cursor) return;
    pending.current?.controller.abort();
    const controller = new AbortController();
    const request = { cursor, controller };
    pending.current = request;
    setPendingCursor(cursor);
    setLoadError(undefined);
    try {
      const response = await fetch(
        `/api/v1/views/worker_detail/${encodeURIComponent(workerSessionId)}/timeline?before=${encodeURIComponent(cursor)}&limit=20`,
        { headers: { Accept: "application/json" }, signal: controller.signal },
      );
      if (!response.ok) throw new Error("Older Worker history is unavailable.");
      const raw = await response.json();
      if (!Array.isArray(raw?.turns) || typeof raw.has_more !== "boolean" ||
          (raw.has_more && (typeof raw.next_cursor !== "string" || !raw.next_cursor))) {
        throw new Error("Invalid Worker timeline page.");
      }
      const older: WorkerTimelinePage = { turns: raw.turns.map((turn: WorkerTimelineTurn) => ({ ...turn, rework_target: readReworkTarget(turn.rework_target) })),
        has_more: raw.has_more, next_cursor: raw.next_cursor };
      if (controller.signal.aborted) return;
      setHistory((current) => {
        if (current.page.next_cursor !== cursor) return current;
        const seen = new Set(current.page.turns.map((turn) => turn.agent_turn_id));
        const additions = older.turns.filter((turn) => !seen.has(turn.agent_turn_id));
        return { ...current, page: { ...older, turns: [...current.page.turns, ...additions] } };
      });
    } catch (cause) {
      if (!controller.signal.aborted) {
        setLoadError({ cursor, message: cause instanceof Error ? cause.message : "Older Worker history is unavailable." });
      }
    } finally {
      if (pending.current === request) {
        pending.current = null;
        setPendingCursor(undefined);
      }
    }
  };
  const loading = pendingCursor !== undefined && pendingCursor === cursor;

  const focus = (turn?: WorkerTimelineTurn) => {
    setFocusedRun(turn?.worker_run_id);
    onRound?.(turn);
  };
  const navigation = ordered.length > 0 ? <nav className="turn-navigation" aria-label="Conversation turns">
      <strong>会话轮次</strong>
      <div>
        <button type="button" aria-label="All turns" aria-pressed={!focused} onClick={() => focus()}><b><List size={13} /></b><span>全部轮次</span></button>
        {[...grouped.values()].map((turn, index) => {
          const label = hasMore ? formatTime(turn.started_at) : `Turn ${index + 1}`;
          return <button key={turn.worker_run_id} type="button" aria-label={`${label} ${humanStatus(turn.status)}`}
            title={shortPrompt(turn.prompt) || label} aria-pressed={turn.worker_run_id === focusedRun} onClick={() => focus(turn)}>
            <b>{hasMore ? "·" : `R${index + 1}`}</b>
            <span><strong>{shortPrompt(turn.prompt) || label}</strong><small>{humanStatus(turn.status)}</small></span>
          </button>;
        })}
      </div>
    </nav> : null;
  const controls = <>{navigation}
    {hasMore ? <button className="load-history" onClick={() => void loadOlder()} disabled={loading}>
      {loading ? <LoaderCircle size={14} className="spin" /> : <Clock3 size={14} />}
      Load older activity
    </button> : null}
    {loadError && loadError.cursor === cursor ? <p className="timeline-warning" role="alert">{loadError.message}</p> : null}
  </>;
  return <div className="timeline" aria-label="Worker timeline">
    {navigationHost ? createPortal(controls, navigationHost) : controls}
    <div aria-label="Durable Worker history">
      {visible.length > 0 ? visible.map((turn) => (
        <TurnGroup key={turn.agent_turn_id} number={roundNumbers.get(turn.worker_run_id)} turn={turn} artifactIndex={artifactIndex} onArtifact={onArtifact} />
      )) : <p className="timeline-warning">No durable Worker activity yet.</p>}
    </div>
    <LiveActivity transient={liveParts} />
  </div>;
}

function shortPrompt(prompt: string): string {
  return prompt.trim().split("\n", 1)[0] ?? "";
}

function extendHistory(previous: WorkerTimelinePage, latest: WorkerTimelinePage): WorkerTimelinePage {
  // The server returns newest first. Only join history if the new oldest turn
  // is already covered, so pagination cannot jump across an unseen interval.
  if (!latest.has_more || latest.turns.length === 0) return latest;
  const oldest = latest.turns[latest.turns.length - 1];
  const anchor = previous.turns.findIndex((turn) => turn.agent_turn_id === oldest.agent_turn_id);
  if (anchor < 0 || anchor === previous.turns.length - 1) return latest;
  return {
    ...previous,
    turns: [...latest.turns, ...previous.turns.slice(anchor + 1)],
  };
}

function TurnGroup({ turn, number, artifactIndex, onArtifact }: {
  number?: number;
  turn: WorkerTimelineTurn;
  artifactIndex: ReadonlyMap<string, ArtifactSummary>;
  onArtifact: (artifactId: string) => void;
}) {
  const target = turn.rework_target;
  const reports = new Map<string, ArtifactSummary>();
  for (const part of turn.parts) {
    if (part.part_type !== "artifact") continue;
    const artifact = artifactIndex.get(stringValue(part.payload.artifact_id));
    if (artifact?.type === "report" && artifact.report_key && artifact.completeness === "complete" &&
        artifact.worker_run_id === turn.worker_run_id && artifact.agent_turn_id === turn.agent_turn_id) {
      reports.set(artifact.artifact_id, artifact);
    }
  }
  return <section className="turn-group" aria-label={`Agent turn ${turn.agent_turn_id}`}>
    <header className="turn-group-header">
      <div>{number && <strong>第 {number} 轮</strong>}<time dateTime={turn.started_at}>{formatTime(turn.started_at)}</time></div>
      <span className={`turn-state turn-${turn.status}`}>{humanStatus(turn.status)}</span>
    </header>
    <article className="timeline-entry timeline-prompt" aria-label="本轮输入">
      <span className="timeline-icon timeline-input"><MessageSquareText size={15} /></span>
      <div><header><strong>本轮输入</strong></header><p>{turn.prompt}</p></div>
    </article>
    {target ? <div className="timeline-entry timeline-rework-target" role="group" aria-label="Rework target">
      <GitBranch size={15} /><div><strong>返工产物</strong>
        <button type="button" className="timeline-artifact-link" onClick={() => onArtifact(target.artifact_id)}>{target.artifact_id}</button>
        <details><summary>来源与摘要</summary><dl>
          <dt>来源 Run</dt><dd>{target.source_worker_run_id}</dd>
          <dt>SHA-256</dt><dd>{target.artifact_sha256}</dd>
        </dl></details>
      </div>
    </div> : null}
    <TurnParts parts={turn.parts} reports={reports} settled={turn.status === "completed" && turn.checkpoint_complete} onArtifact={onArtifact} />
    <details className="turn-execution">
      <summary><Terminal size={15} /> 执行详情 <span>{humanStatus(turn.status)}</span></summary>
      <dl>
        <div><dt>Run</dt><dd>{turn.worker_run_id}</dd></div>
        <div><dt>Turn</dt><dd>{turn.agent_turn_id}</dd></div>
        <div><dt>Started</dt><dd>{formatTime(turn.started_at)}</dd></div>
        {turn.terminal_at ? <div><dt>Finished</dt><dd>{formatTime(turn.terminal_at)}</dd></div> : null}
        <div><dt>Display checkpoint</dt><dd>{turn.checkpoint_complete ? "Complete" : "Pending"}</dd></div>
      </dl>
    </details>
    {turn.backfill_status === "non_backfillable" ? <p className="timeline-warning">
      Earlier rich output was not captured for this turn. Trace and Artifact evidence remain available.
    </p> : null}
  </section>;
}

function TurnParts({ parts, reports, settled, onArtifact }: {
  parts: DisplayPart[];
  reports: ReadonlyMap<string, ArtifactSummary>;
  settled: boolean;
  onArtifact: (artifactId: string) => void;
}) {
  const groups: DisplayPart[][] = [];
  for (const part of parts) {
    const recent = groups.at(-1);
    if (part.part_type === "tool" && recent?.[0].part_type === "tool") recent.push(part);
    else groups.push([part]);
  }
  const reportKeys = settled
    ? new Set([...reports.values()].flatMap((report) => report.report_key ? [report.report_key] : []))
    : undefined;
  return <>{groups.map(([part, ...rest]) => {
    if (rest.length === 0) return <DisplayPartView key={part.part_id} part={part}
      reportLabel={reports.get(stringValue(part.payload.artifact_id))?.label} reportKeys={reportKeys} onArtifact={onArtifact} />;
    const tools = [part, ...rest];
    const duration = tools.reduce((total, tool) => total + numberValue(tool.payload.duration_ms), 0);
    return <details className="studio-tool-group" key={part.part_id}>
      <summary><Terminal size={14} /> {tools.length} 个执行步骤 {duration > 0 ? <small>{duration} ms</small> : null}</summary>
      {tools.map((tool) => <ToolPart key={tool.part_id} part={tool} />)}
    </details>;
  })}
    {parts.length > 0 && groups.every(([part]) => part.part_type !== "tool")
      ? <small className="studio-no-tools">本轮无工具事件</small> : null}
  </>;
}
function isNamedReportOutput(content: string, reportKeys: ReadonlySet<string>): boolean {
  const marker = /^:::switchback-reports-v1\r?\n/.exec(content);
  if (!marker || reportKeys.size === 0) return false;
  try {
    const entries: unknown = JSON.parse(content.slice(marker[0].length));
    if (!Array.isArray(entries) || entries.length !== reportKeys.size) return false;
    const remaining = new Set(reportKeys);
    return entries.every((entry) => typeof entry?.key === "string" && typeof entry?.markdown === "string" &&
      entry.markdown.trim() && Object.keys(entry).length === 2 && remaining.delete(entry.key));
  } catch {
    return false;
  }
}

function DisplayPartView({ part, reportLabel, reportKeys, onArtifact }: {
  part: DisplayPart;
  reportLabel?: string;
  reportKeys?: ReadonlySet<string>;
  onArtifact: (artifactId: string) => void;
}) {
  const payload = part.payload;
  if (part.part_type === "text" || part.part_type === "reasoning_summary") {
    const content = stringValue(payload.content);
    const namedOutput = part.part_type === "text" && part.lifecycle_status === "completed" &&
      reportKeys && isNamedReportOutput(content, reportKeys);
    const label = part.part_type === "text" ? "Agent 回复" : "推理摘要";
    return <article className="timeline-entry" aria-label={label}>
      <span className="timeline-icon timeline-agent"><Bot size={15} /></span>
      <div className="timeline-rich"><header><strong>{label}</strong><StatusText status={part.lifecycle_status} /></header>
        {namedOutput ? <details className="studio-tool-group">
          <summary>查看原始交付数据</summary>
          <pre>{content}</pre>
        </details> : <SafeMarkdown>{content}</SafeMarkdown>}
      </div>
    </article>;
  }
  if (part.part_type === "tool") return <ToolPart part={part} />;
  if (part.part_type === "artifact") {
    const artifactID = stringValue(payload.artifact_id);
    return <article className="timeline-entry">
      <span className="timeline-icon timeline-artifact"><FileText size={15} /></span>
      <div><header><strong>产物已生成</strong><StatusText status={part.lifecycle_status} /></header>
        <button className="timeline-artifact-link" onClick={() => onArtifact(artifactID)}>
          {reportLabel || stringValue(payload.label) || humanStatus(stringValue(payload.type))}
        </button>
      </div>
    </article>;
  }
  if (part.part_type === "error") {
    return <article className="timeline-entry timeline-critical">
      <span className="timeline-icon timeline-error"><AlertCircle size={15} /></span>
      <div><header><strong>Execution issue</strong><StatusText status={part.lifecycle_status} /></header>
        <p>{stringValue(payload.message)}</p>
        {stringValue(payload.recovery) ? <small>{stringValue(payload.recovery)}</small> : null}
      </div>
    </article>;
  }
  const approval = part.part_type === "approval";
  return <article className="timeline-entry">
    <span className={`timeline-icon timeline-${approval ? "approval" : "activity"}`}>
      {approval ? <Clock3 size={15} /> : <Radio size={15} />}
    </span>
    <div><header><strong>{stringValue(payload.title) || (approval ? "Approval" : "Activity")}</strong>
      <StatusText status={part.lifecycle_status} />
    </header>
      {stringValue(payload.detail) || stringValue(payload.target) ? <p>{stringValue(payload.detail) || stringValue(payload.target)}</p> : null}
    </div>
  </article>;
}

function ToolPart({ part }: { part: DisplayPart }) {
  const payload = part.payload;
  const args = objectValue(payload.arguments);
  const locations = arrayValue(payload.locations);
  const ref = stringValue(payload.tool_call_ref);
  const exitCode = Number.isSafeInteger(payload.exit_code) ? String(payload.exit_code) : "";
  const output = stringValue(payload.output);
  const preview = useRef<HTMLPreElement>(null);
  const truncated = payload.output_truncated === true;
  const jump = (edge: "start" | "end") => {
    const element = preview.current;
    if (!element) return;
    element.focus({ preventScroll: true });
    element.scrollTo(0, edge === "start" ? 0 : element.scrollHeight);
  };
  return <article className="timeline-entry tool-entry">
    <span className="timeline-icon timeline-tool"><Terminal size={15} /></span>
    <details>
      <summary>
        <span><strong>{stringValue(payload.title) || "Tool call"}</strong><StatusText status={part.lifecycle_status} /></span>
        <span>{numberValue(payload.duration_ms) ? `${numberValue(payload.duration_ms)} ms` : ""}<ChevronDown size={14} /></span>
      </summary>
      <div className="tool-details">
        {ref || exitCode || Object.keys(args).length ? <dl>
          {ref ? <div><dt>调用标识</dt><dd>{ref}</dd></div> : null}
          {exitCode ? <div><dt>退出码</dt><dd>{exitCode}</dd></div> : null}
          {Object.entries(args).map(([key, value]) =>
            <div key={key}><dt>{key}</dt><dd>{String(value)}</dd></div>)}
        </dl> : null}
        {output ? <>
          <div className="tool-output-header">
            <small>{truncated ? "输出片段（已截断）" : "输出片段"}</small>
            {truncated ? <>
              <button type="button" onClick={() => jump("start")}>跳到开头</button>
              <button type="button" onClick={() => jump("end")}>跳到末尾</button>
            </> : null}
          </div>
          <pre ref={preview} role={truncated ? "region" : undefined} tabIndex={truncated ? 0 : undefined}
            aria-label={truncated ? `输出片段（已截断） ${ref}`.trim() : undefined}>{output}</pre>
        </> : null}
        {locations.length ? <ul>{locations.map((location, index) =>
          <li key={`${stringValue(location.path)}-${index}`}>{stringValue(location.path)}{location.line ? `:${location.line}` : ""}</li>)}</ul> : null}
      </div>
    </details>
  </article>;
}

function LiveActivity({ transient }: { transient: TransientDisplayDelta[] }) {
  const text = transient.map((item) => typeof item.payload.text === "string" ? item.payload.text : "").join("");
  if (!text) return null;
  return <article className="timeline-entry live-activity" aria-label="Live Worker activity" aria-live="polite">
    <span className="timeline-icon timeline-agent"><Radio size={15} /></span>
    <div><header><strong>Agent</strong><span className="live-dot">Streaming</span></header>
      <SafeMarkdown>{text}</SafeMarkdown>
    </div>
  </article>;
}

function StatusText({ status }: { status: string }) {
  return <span className="part-status">{humanStatus(status)}</span>;
}

function formatTime(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.valueOf()) ? value : date.toLocaleString();
}

function humanStatus(value: string) {
  return value.split("_").map((part) => part ? part[0].toUpperCase() + part.slice(1) : part).join(" ");
}

function stringValue(value: unknown) {
  return typeof value === "string" ? value : "";
}

function numberValue(value: unknown) {
  return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function objectValue(value: unknown): Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : {};
}

function arrayValue(value: unknown): Array<Record<string, unknown>> {
  return Array.isArray(value) ? value.filter((item) => typeof item === "object" && item !== null) as Array<Record<string, unknown>> : [];
}
