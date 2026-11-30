import {
  AlertCircle,
  Bot,
  CheckCircle2,
  ChevronDown,
  Clock3,
  FileText,
  GitBranch,
  LoaderCircle,
  Radio,
  Terminal,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type {
  DisplayPart,
  TransientDisplayDelta,
  WorkerTimelinePage,
  WorkerTimelineTurn,
} from "../../api/contracts";
import { SafeMarkdown } from "../../components/SafeMarkdown";

export function WorkerTimeline({
  workerSessionId,
  initialGroups,
  initialCursor,
  initialHasMore,
  transient,
  onArtifact,
}: {
  workerSessionId: string;
  initialGroups: WorkerTimelineTurn[];
  initialCursor?: string;
  initialHasMore: boolean;
  transient: TransientDisplayDelta[];
  onArtifact: (artifactId: string) => void;
}) {
  const latest = useMemo<WorkerTimelinePage>(() => ({
    turns: initialGroups, next_cursor: initialCursor, has_more: initialHasMore,
  }), [initialCursor, initialGroups, initialHasMore]);
  const [history, setHistory] = useState({ latest, page: latest });
  const page = history.latest === latest ? history.page : extendHistory(history.page, latest);
  if (history.latest !== latest) setHistory({ latest, page });

  const [pendingCursor, setPendingCursor] = useState<string>();
  const [loadError, setLoadError] = useState<{ cursor: string; message: string }>();
  const [focusedTurn, setFocusedTurn] = useState<string>();
  const pending = useRef<{ cursor: string; controller: AbortController }>(null);
  const { next_cursor: cursor, has_more: hasMore } = page;
  const ordered = useMemo(() => [...page.turns].reverse(), [page.turns]);
  const visibleTurn = page.turns.find((turn) => turn.agent_turn_id === focusedTurn);
  const settledStreams = new Set(page.turns.filter((turn) => turn.terminal_at ||
    ["completed", "failed", "cancelled", "timed_out"].includes(turn.status))
    .map((turn) => turn.display_stream_id));
  const liveParts = transient.filter((part) => !settledStreams.has(part.display_stream_id) &&
    (!visibleTurn || visibleTurn.display_stream_id === part.display_stream_id));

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
      const older = await response.json() as WorkerTimelinePage;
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

  return <div className="timeline" aria-label="Worker timeline">
    {ordered.length > 0 ? <nav className="turn-navigation" aria-label="Conversation turns">
      <strong>Conversation</strong>
      <div>
        <button type="button" aria-pressed={!visibleTurn} onClick={() => setFocusedTurn(undefined)}>All turns</button>
        {ordered.map((turn, index) => <button key={turn.agent_turn_id} type="button"
          aria-pressed={turn.agent_turn_id === visibleTurn?.agent_turn_id}
          onClick={() => setFocusedTurn(turn.agent_turn_id)}>
          {hasMore ? formatTime(turn.started_at) : `Turn ${index + 1}`}
          <span>{humanStatus(turn.status)}</span>
        </button>)}
      </div>
    </nav> : null}
    {hasMore ? <button className="load-history" onClick={() => void loadOlder()} disabled={loading}>
      {loading ? <LoaderCircle size={14} className="spin" /> : <Clock3 size={14} />}
      Load older activity
    </button> : null}
    {loadError && loadError.cursor === cursor ? <p className="timeline-warning" role="alert">{loadError.message}</p> : null}
    <div aria-label="Durable Worker history">
      {ordered.length > 0 ? (visibleTurn ? [visibleTurn] : ordered).map((turn) => (
        <TurnGroup key={turn.agent_turn_id} turn={turn} onArtifact={onArtifact} />
      )) : <p className="timeline-warning">No durable Worker activity yet.</p>}
    </div>
    <LiveActivity transient={liveParts} />
  </div>;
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

function TurnGroup({ turn, onArtifact }: { turn: WorkerTimelineTurn; onArtifact: (artifactId: string) => void }) {
  return <section className="turn-group" aria-label={`Agent turn ${turn.agent_turn_id}`}>
    <header className="turn-group-header">
      <div><span>Run {shortID(turn.worker_run_id)}</span><span>Turn {shortID(turn.agent_turn_id)}</span></div>
      <span className={`turn-state turn-${turn.status}`}>{humanStatus(turn.status)}</span>
    </header>
    <article className="timeline-entry timeline-prompt">
      <span className="timeline-icon timeline-user"><GitBranch size={15} /></span>
      <div><header><strong>You</strong><time>{formatTime(turn.started_at)}</time></header><p>{turn.prompt}</p></div>
    </article>
    {turn.parts.map((part) => <DisplayPartView key={part.part_id} part={part} onArtifact={onArtifact} />)}
    <details className="turn-execution">
      <summary><Terminal size={15} /> Execution details <span>{humanStatus(turn.status)}</span></summary>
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

function DisplayPartView({ part, onArtifact }: { part: DisplayPart; onArtifact: (artifactId: string) => void }) {
  const payload = part.payload;
  if (part.part_type === "text" || part.part_type === "reasoning_summary") {
    return <article className="timeline-entry">
      <span className="timeline-icon timeline-agent"><Bot size={15} /></span>
      <div className="timeline-rich"><header><strong>Agent</strong><StatusText status={part.lifecycle_status} /></header>
        <SafeMarkdown>{stringValue(payload.content)}</SafeMarkdown>
      </div>
    </article>;
  }
  if (part.part_type === "tool") return <ToolPart part={part} />;
  if (part.part_type === "artifact") {
    const artifactID = stringValue(payload.artifact_id);
    return <article className="timeline-entry">
      <span className="timeline-icon timeline-artifact"><FileText size={15} /></span>
      <div><header><strong>Artifact ready</strong><StatusText status={part.lifecycle_status} /></header>
        <button className="timeline-artifact-link" onClick={() => onArtifact(artifactID)}>
          {stringValue(payload.label) || humanStatus(stringValue(payload.type))}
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
  return <article className="timeline-entry tool-entry">
    <span className="timeline-icon timeline-tool"><Terminal size={15} /></span>
    <details>
      <summary>
        <span><strong>{stringValue(payload.title) || "Tool call"}</strong><StatusText status={part.lifecycle_status} /></span>
        <span>{numberValue(payload.duration_ms) ? `${numberValue(payload.duration_ms)} ms` : ""}<ChevronDown size={14} /></span>
      </summary>
      <div className="tool-details">
        {Object.keys(args).length ? <dl>{Object.entries(args).map(([key, value]) =>
          <div key={key}><dt>{key}</dt><dd>{String(value)}</dd></div>)}</dl> : null}
        {stringValue(payload.output) ? <pre>{stringValue(payload.output)}</pre> : null}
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

function shortID(value: string) {
  return value.length > 18 ? `${value.slice(0, 9)}…${value.slice(-6)}` : value;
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
