import { Link } from "react-router";
import { findingLocation, type FindingTarget } from "./PatchReview";
import { ArtifactHistory } from "./workbench/ArtifactHistory";
import { SubscriptionLink } from "../subscription/SubscriptionPage";
import {
  AlertCircle,
  Check,
  Clock3,
  Activity,
  ChevronLeft,
  MessageSquare,
  Maximize2,
  Minimize2,
} from "lucide-react";
import type { ActionRef, ArtifactSummary, TransientDisplayDelta, WorkerDetailData, WorkerTimelineTurn } from "../../api/contracts";
import {
  GatewayCommandError,
  type CommandResult,
  type WorkerCommandRequest,
} from "../../api/workerCommands";
import { newTaskIdempotencyKey, type TaskCommandRequest, type TaskContinuationRequest } from "../../api/taskCommands";
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
} from "react";
import { StatusBadge } from "../../components/ui/StatusBadge";
import type { PendingCommand } from "../../state/clientViewReplica";
import { SessionCloseControl } from "./components/SessionCloseControl";
import { ApprovalControls } from "./components/ApprovalControls";
import { WorkerCommandComposer } from "./components/WorkerCommandComposer";
import {
  CommandAuthoritySupersededError,
  isUnknownDelivery,
  type UnknownTaskDeliveryAttempt,
  useWorkerCommandAuthority,
} from "./useWorkerCommandAuthority";
import { WorkerTimeline } from "./WorkerTimeline";
import { WorkerDiagnostics } from "./WorkerDiagnostics";
import { ArtifactWorkbench } from "./workbench/ArtifactWorkbench";
import "./workerStudio.css";

const minimumWorkbenchWidth = 300;
const defaultWorkbenchWidth = 360;
const workbenchResizeStep = 24;

type StudioPane = "deliverables" | "conversation" | "rounds";

type ReworkArtifactTarget = {
  artifactId: string;
  taskId: string;
  revision: number;
  checksum: string;
  issue?: FindingTarget;
};

export function WorkerDetailPage({
  worker,
  viewEpoch,
  transient = [],
  availableActions = [],
  pendingCommands = [],
  mutationsEnabled = true,
  onCommand = async () => { throw new Error("command client unavailable"); },
  onTaskCommand = async () => { throw new Error("Task command client unavailable"); },
  onTaskContinue = async () => { throw new Error("Task continuation client unavailable"); },
  onStale = async () => {},
}: {
  worker: WorkerDetailData;
  viewEpoch?: number;
  transient?: TransientDisplayDelta[];
  availableActions?: ActionRef[];
  pendingCommands?: readonly PendingCommand[];
  mutationsEnabled?: boolean;
  onCommand?: (request: WorkerCommandRequest) => Promise<CommandResult>;
  onTaskCommand?: (request: TaskCommandRequest) => Promise<CommandResult>;
  onTaskContinue?: (request: TaskContinuationRequest) => Promise<CommandResult>;
  onStale?: () => Promise<void>;
}) {
  const commandAuthority = useWorkerCommandAuthority({
    worker,
    availableActions,
    pendingCommands,
    mutationsEnabled,
    onCommand,
    onTaskCommand,
    onTaskContinue,
  });
  const { commandTarget, taskContinuationTarget } = commandAuthority;
  const [workbenchMaximum, setWorkbenchMaximum] = useState(() => maximumWorkbenchWidth());
  const [workbenchWidth, setWorkbenchWidth] = useState(() =>
    clampWorkbenchWidth(defaultWorkbenchWidth, maximumWorkbenchWidth()));
  useEffect(() => {
    const resize = () => {
      const maximum = maximumWorkbenchWidth();
      setWorkbenchMaximum(maximum);
      setWorkbenchWidth((current) => clampWorkbenchWidth(current, maximum));
    };
    window.addEventListener("resize", resize);
    return () => window.removeEventListener("resize", resize);
  }, []);
  const [pane, setPane] = useState<StudioPane>("deliverables");
  const [reading, setReading] = useState(false);
  useEffect(() => {
    if (!reading) return;
    const exitOnEscape = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented) setReading(false);
    };
    window.addEventListener("keydown", exitOnEscape);
    return () => window.removeEventListener("keydown", exitOnEscape);
  }, [reading]);
  const [railCollapsed, setRailCollapsed] = useState(false);
  const [conversationCollapsed, setConversationCollapsed] = useState(false);
  const [roundHost, setRoundHost] = useState<HTMLDivElement | null>(null);
  const [diagnosticsOpen, setDiagnosticsOpen] = useState(false);
  const diagnosticsDrawer = useRef<HTMLDivElement>(null);
  // A confirmed close is final even if the next detail snapshot is still stale.
  const [closedSession, setClosedSession] = useState<string>();
  const sessionStatus = closedSession === worker.worker_session_id ? "closed" : worker.status;
  const statusLabel = worker.task_status_label ?? humanStatus(canonicalTaskStatus(worker.task_status) ?? sessionStatus);
  const awaitingRefresh = sessionStatus !== worker.status;
  const sessionTone = awaitingRefresh ? "danger" : worker.status_tone;
  const runtimeHealth = awaitingRefresh ? "Awaiting refresh" : runtimeHealthLabel(worker);
  const scope = `${worker.worker_session_id}:${viewEpoch ?? "initial"}`;
  const [focusedRound, setFocusedRound] = useState<{
    scope: string;
    round?: Pick<WorkerTimelineTurn, "worker_run_id" | "agent_turn_id">;
    reportSeries?: { taskID: string; reportKey: string };
  }>();
  const focus = focusedRound?.scope === scope ? focusedRound : undefined;
  const round = focus?.round;
  const focusedRunId = round?.worker_run_id;
  const [viewedArtifact, setViewedArtifact] = useState<{ scope: string; artifact?: ArtifactSummary }>();
  const viewed = viewedArtifact?.scope === scope ? viewedArtifact.artifact : undefined;
  const historical = Boolean((focusedRunId && focusedRunId !== worker.active_worker_run_id) ||
    (viewed && ((worker.active_worker_run_id && viewed.worker_run_id !== worker.active_worker_run_id) ||
      (viewed.task_id && worker.bound_task_id && viewed.task_id !== worker.bound_task_id))));
  const selectArtifact = useCallback((artifact?: ArtifactSummary) => setViewedArtifact({ scope, artifact }), [scope]);
  const selectRound = (round?: Pick<WorkerTimelineTurn, "worker_run_id" | "agent_turn_id">) => {
    const reportSeries = round && viewed?.type === "report" && viewed.task_id && viewed.report_key
      ? { taskID: viewed.task_id, reportKey: viewed.report_key }
      : undefined;
    setFocusedRound({ scope, round, reportSeries });
    setRequestedArtifact(undefined);
    setPane("deliverables");
  };
  const openArtifact = (id: string) => {
    selectArtifact(worker.artifacts.find((artifact) => artifact.artifact_id === id));
    setRequestedArtifact(id);
    setPane("deliverables");
  };
  const [requestedArtifact, setRequestedArtifact] = useState<string>();
  const [reworkArtifact, setReworkArtifact] = useState<ReworkArtifactTarget>();
  const reworkEditor = useRef<HTMLTextAreaElement>(null);
  const clearRequestedArtifact = useCallback(() => setRequestedArtifact(undefined), []);
  // A failed rework has no new artifact. Selecting an earlier report keeps
  // that report read-only without hiding the current Task's cancellation.
  const cancelCurrent = canCancelLostTask(worker, availableActions);
  const hasReviewAction = availableActions.some((action) =>
    (action.action === "task.accept" || action.action === "task.rework" || action.action === "task.cancel") &&
    action.target_id === worker.bound_task_id &&
    action.expected_revision === worker.task_revision,
  );
  useEffect(() => {
    if (reworkArtifact?.issue && (viewed?.artifact_id !== reworkArtifact.artifactId ||
        viewed.checksum !== reworkArtifact.checksum || worker.task_revision !== reworkArtifact.revision)) {
      setReworkArtifact(undefined);
    }
  }, [reworkArtifact, viewed, worker.task_revision]);
  const canTargetRework = (artifact: ArtifactSummary, revision?: number) =>
    (revision === undefined || revision === worker.task_revision) &&
    !historical && mutationsEnabled && worker.task_status === "delivered" && Boolean(worker.active_worker_run_id) &&
    artifact.worker_run_id === worker.active_worker_run_id && artifact.task_id === worker.bound_task_id &&
    artifact.completeness === "complete" && !commandAuthority.taskDecisionMutationBlocked("rework") &&
    availableActions.some((action) => action.action === "task.rework" &&
      action.target_id === artifact.task_id && action.expected_revision === worker.task_revision);
  const targetedArtifact = reworkArtifact?.taskId === worker.bound_task_id &&
    reworkArtifact?.revision === worker.task_revision
    ? worker.artifacts.find((artifact) => artifact.artifact_id === reworkArtifact?.artifactId && artifact.checksum === reworkArtifact.checksum &&
      artifact.task_id === worker.bound_task_id && artifact.worker_run_id === worker.active_worker_run_id &&
      artifact.completeness === "complete") : undefined;
  const focusRework = (artifact: ArtifactSummary, issue?: FindingTarget) => {
    if (!canTargetRework(artifact, issue?.revision) || !worker.bound_task_id || !worker.task_revision) return;
    setReworkArtifact({
      artifactId: artifact.artifact_id, checksum: artifact.checksum,
      taskId: worker.bound_task_id, revision: worker.task_revision, issue,
    });
    reworkEditor.current?.focus();
  };
  const startResize = (event: ReactPointerEvent<HTMLButtonElement>) => {
    event.preventDefault();
    const startX = event.clientX;
    const startWidth = workbenchWidth;
    const move = (next: PointerEvent) => {
      setWorkbenchWidth(clampWorkbenchWidth(
        startWidth + startX - next.clientX,
        maximumWorkbenchWidth(),
      ));
    };
    const stop = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", stop);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", stop, { once: true });
  };
  const resizeWithKeyboard = (event: ReactKeyboardEvent<HTMLButtonElement>) => {
    const direction = event.key === "ArrowLeft" ? 1 : event.key === "ArrowRight" ? -1 : 0;
    if (direction === 0) return;
    event.preventDefault();
    setWorkbenchWidth((current) => clampWorkbenchWidth(
      current + direction * workbenchResizeStep,
      maximumWorkbenchWidth(),
    ));
  };
  return (
    <main className="worker-grid worker-studio" data-layout="worker-focused" data-reading={reading} data-pane={pane}
      data-rail-collapsed={railCollapsed} data-conversation-collapsed={conversationCollapsed}
      style={{ "--workbench-width": `${workbenchWidth}px` } as CSSProperties}>
      <nav className="studio-mobile-nav" aria-label="Worker views">
        {([["deliverables", "交付产物"], ["conversation", "对话与过程"], ["rounds", "任务与轮次"]] as const).map(([id, label]) =>
          <button type="button" key={id} aria-pressed={pane === id} onClick={() => setPane(id)}>{label}</button>)}
      </nav>
      <aside className="studio-round-rail" aria-label="任务与轮次">
        <div className="studio-rail-heading">
          <Link to="/tasks" title="返回任务列表" aria-label="返回任务列表"><ChevronLeft size={16} /><span>任务交付</span></Link>
          <button className="icon-button studio-rail-toggle" type="button" aria-label={railCollapsed ? "展开轮次栏" : "收起轮次栏"} aria-expanded={!railCollapsed} onClick={() => setRailCollapsed(!railCollapsed)}><ChevronLeft size={15} /></button>
        </div>
        <div className="studio-round-host" ref={setRoundHost} />
        <ArtifactHistory artifacts={worker.artifacts} runID={focusedRunId} selectedID={viewed?.artifact_id}
          onOpen={openArtifact} />
      </aside>
      <section className="studio-stage">
        <header className="studio-task-header">
          <StudioTaskTitle key={scope + worker.bound_task_id} worker={worker} />
          <div className="studio-header-actions">
            <StatusBadge label={statusLabel} tone={worker.task_status === "completed" ? "success" : sessionTone} />
            <details className="studio-diagnostics" onToggle={({ currentTarget }) => {
              setDiagnosticsOpen(currentTarget.open);
              // Start each explicit open at Runtime. Live updates leave the reader in place.
              const drawer = diagnosticsDrawer.current;
              if (currentTarget.open && drawer) {
                drawer.scrollTop = 0;
                drawer.scrollIntoView?.({ block: "nearest", inline: "nearest" });
              }
            }}>
              <summary><Activity size={15} /> 运行诊断</summary>
              <div className="studio-diagnostics-drawer" ref={diagnosticsDrawer} role="region" aria-label="运行诊断" tabIndex={0}>
                <dl className="metadata-list studio-runtime">
                  <div><dt>Runtime</dt><dd>{runtimeHealth} · Generation {worker.runtime_generation}</dd></div>
                </dl>
                <ExecutionStatus worker={worker} />
                <dl className="metadata-list">
                  <div><dt>Session</dt><dd>{worker.worker_session_id}</dd></div>
                  <div><dt>Run</dt><dd>{worker.active_worker_run_id ?? "None"}</dd></div>
                  <div><dt>Profile</dt><dd>{worker.agent_profile}</dd></div>
                </dl>
                {/* Keep the original close request and its receipt together across drawer toggles. */}
                <SessionCloseControl key={worker.worker_session_id} session={worker.worker_session_id}
                  revision={worker.session_revision} status={sessionStatus} onClosed={setClosedSession}
                  enabled={diagnosticsOpen && mutationsEnabled && (!historical || sessionStatus === "lost")} refresh={onStale} />
                {diagnosticsOpen ? <WorkerDiagnostics sessionId={worker.worker_session_id}
                  runId={round?.worker_run_id ?? worker.active_worker_run_id}
                  turnId={round?.agent_turn_id ?? (worker.active_worker_run_id ? worker.active_agent_turn_id : undefined)} /> : null}
              </div>
            </details>
            <button type="button" className="icon-button studio-focus" aria-pressed={reading}
              aria-label="专注阅读" title={reading ? "退出专注阅读 (Esc)" : "专注阅读"}
              onClick={() => setReading(!reading)}>
              {reading ? <Minimize2 size={16} /> : <Maximize2 size={16} />}
              {reading && <span>退出阅读</span>}
            </button>
            {conversationCollapsed && !reading ? <button className="secondary-button studio-show-conversation" type="button" onClick={() => setConversationCollapsed(false)}><MessageSquare size={15} /> 对话</button> : null}
          </div>
        </header>
        <RuntimeRecoveryStatus worker={worker} sessionStatus={sessionStatus} />
        <div className="studio-stage-scroll">
          <ArtifactWorkbench
            key={`${scope}:${focusedRunId ?? "all"}`}
            artifacts={worker.artifacts}
            focusedRunId={focusedRunId}
            preferredReportSeries={focus?.reportSeries}
            requestedArtifact={requestedArtifact}
            onRequestedArtifactHandled={clearRequestedArtifact}
            onSelectionChange={selectArtifact}
            canTargetRework={canTargetRework}
            onTargetRework={focusRework}
          />
        </div>
        {historical || worker.task_status === "completed" || (worker.task_status === "delivered" && !hasReviewAction)
          ? <div className="studio-readonly" role="status">
            {historical ? "历史交付 · 只读" : worker.task_status === "completed" ? "交付已验收 · 归档只读" : "当前交付 · 只读"}
          </div> : null}
        {hasReviewAction ? <section className="studio-decision" hidden={historical && !cancelCurrent} aria-label={cancelCurrent ? "当前任务" : "Delivery review"}>
          <span className="studio-revision">{cancelCurrent ? "当前任务版本" : "Task revision"} {worker.task_revision}</span>
          <ReviewActions
            key={`review-actions-${worker.worker_session_id}-${worker.bound_task_id ?? "none"}-${commandAuthority.taskDecisionAuthorityKey}`}
            worker={worker}
            availableActions={availableActions}
            mutationBlocked={(action) => (historical && action !== "cancel") || commandAuthority.taskDecisionMutationBlocked(action)}
            retryBlocked={(attempt) => (historical && attempt.request.action !== "cancel") || commandAuthority.taskDecisionRetryBlocked(attempt)}
            reworkArtifact={targetedArtifact}
            issue={targetedArtifact ? reworkArtifact?.issue : undefined}
            reworkEditor={reworkEditor}
            onClearTarget={() => setReworkArtifact(undefined)}
            onStale={onStale}
            onCommand={commandAuthority.executeTaskCommand}
            onRetryCommand={commandAuthority.executeTaskCommand}
          />
        </section> : null}
      </section>
      <button type="button" role="separator" className="workbench-divider"
        aria-label="Resize conversation panel" aria-orientation="vertical"
        aria-valuemin={minimumWorkbenchWidth} aria-valuemax={workbenchMaximum} aria-valuenow={workbenchWidth}
        title="Drag or use arrow keys to resize the conversation panel"
        onPointerDown={startResize} onKeyDown={resizeWithKeyboard}
      />
      <section className="worker-main studio-conversation">
        <header className="studio-conversation-heading">
          <strong><MessageSquare size={16} /> 对话与过程</strong>
          <button type="button" className="studio-hide-conversation" onClick={() => setConversationCollapsed(true)}>收起</button>
        </header>
        <div className="worker-execution-scroll" data-region="worker-execution">
          <WorkerTimeline
            key={scope}
            workerSessionId={worker.worker_session_id}
            initialGroups={worker.timeline_groups ?? []}
            artifacts={worker.artifacts}
            initialCursor={worker.timeline_cursor}
            initialHasMore={worker.timeline_has_more ?? false}
            transient={transient}
            navigationHost={roundHost}
            onRound={selectRound}
            onArtifact={openArtifact}
          />
          {!historical && worker.waiting_user ? <WaitingUser worker={worker} /> : null}
          <div hidden={historical}><ApprovalControls
            approvals={worker.approvals}
            target={commandTarget}
            availableActions={availableActions}
            authorityGeneration={commandAuthority.approvalAuthorityGeneration}
            mutationBlocked={commandAuthority.approvalMutationBlocked}
            retryBlocked={commandAuthority.approvalRetryBlocked}
            onCommand={commandAuthority.executeApprovalCommand}
            onRetryCommand={commandAuthority.executeApprovalCommand}
          /></div>
        </div>
        <div className="studio-composer" hidden={historical}>
          <WorkerCommandComposer
            key={worker.worker_session_id}
            sessionStatus={sessionStatus}
            interruptedRun={worker.task_status === "waiting_user" && worker.run_status === "waiting_user"}
            target={commandTarget}
            taskContinuationTarget={taskContinuationTarget}
            availableActions={availableActions}
            pendingCount={pendingCommands.length}
            mutationBlocked={commandAuthority.composerMutationBlocked}
            retryBlocked={commandAuthority.composerRetryBlocked}
            authorityGeneration={commandAuthority.composerAuthorityGeneration}
            onCommand={commandAuthority.executeWorkerCommand}
            onTaskContinue={commandAuthority.executeTaskContinuation}
            onStale={onStale}
          />
        </div>
      </section>
    </main>
  );
}

function StudioTaskTitle({ worker }: { worker: WorkerDetailData }) {
  const taskId = worker.bound_task_id;
  const [title, setTitle] = useState<string>();
  useEffect(() => {
    if (!taskId) return;
    const controller = new AbortController();
    void (async () => {
      try {
        const response = await fetch(`/api/v1/views/task_summary/${encodeURIComponent(taskId)}`, { signal: controller.signal, headers: { Accept: "application/json" } });
        if (!response.ok) return;
        const view = await response.json();
        if (!controller.signal.aborted && view.view_type === "task_summary" && view.view_id === taskId &&
          view.data?.task_id === taskId && typeof view.data.title === "string" && view.data.title.trim()) {
          setTitle(view.data.title);
        }
      } catch {
        // The Session heading remains available if the Task projection cannot be read.
      }
    })();
    return () => controller.abort();
  }, [taskId]);
  const firstTurn = worker.timeline_has_more ? undefined : worker.timeline_groups?.at(-1);
  const firstArtifact = worker.artifacts.find((artifact) => taskId && artifact.task_id === taskId);
  const prompt = firstTurn && (!firstArtifact || firstTurn.worker_run_id === firstArtifact.worker_run_id) ? firstTurn.prompt : undefined;
  return <div className="studio-task-title">
    <div className="studio-context">
      <small>{worker.workspace}</small>
      {prompt ? <details><summary>任务要求</summary><p>{prompt}</p></details> : null}
    </div>
    <h1 title={title}>{title ?? (taskId ? "交付工作台" : "Worker 会话")}</h1>
  </div>;
}

function maximumWorkbenchWidth(): number {
  return Math.max(minimumWorkbenchWidth, Math.min(540, window.innerWidth - 618));
}

function clampWorkbenchWidth(width: number, maximum: number): number {
  return Math.min(maximum, Math.max(minimumWorkbenchWidth, width));
}

function ReviewActions({
  worker,
  availableActions,
  mutationBlocked,
  retryBlocked,
  reworkArtifact,
  issue,
  reworkEditor,
  onClearTarget,
  onStale,
  onCommand,
  onRetryCommand,
}: {
  worker: WorkerDetailData;
  availableActions: ActionRef[];
  mutationBlocked: (action: string) => boolean;
  retryBlocked: (attempt: UnknownTaskDeliveryAttempt) => boolean;
  reworkArtifact?: ArtifactSummary;
  issue?: FindingTarget;
  reworkEditor: React.RefObject<HTMLTextAreaElement | null>;
  onClearTarget: () => void;
  onStale: () => Promise<void>;
  onCommand: (attempt: UnknownTaskDeliveryAttempt) => Promise<CommandResult>;
  onRetryCommand: (attempt: UnknownTaskDeliveryAttempt) => Promise<CommandResult>;
}) {
  const [message, setMessage] = useState("");
  const [feedback, setFeedback] = useState<string>();
  const [stale, setStale] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [attempt, setAttempt] = useState<UnknownTaskDeliveryAttempt>();
  const [deliveryUnknown, setDeliveryUnknown] = useState(false);
  const [confirmCancel, setConfirmCancel] = useState<number>();
  const target = worker.bound_task_id && worker.task_revision ? { taskId: worker.bound_task_id, revision: worker.task_revision } : undefined;
  const canAccept = Boolean(target && availableActions.some((action) => action.action === "task.accept" && action.target_id === target.taskId && action.expected_revision === target.revision));
  const canRework = Boolean(target && availableActions.some((action) => action.action === "task.rework" && action.target_id === target.taskId && action.expected_revision === target.revision));
  const canCancel = canCancelLostTask(worker, availableActions);
  const submit = async (deliveryAttempt: UnknownTaskDeliveryAttempt, retry = false) => {
    if (!target) return;
    const request = deliveryAttempt.request;
    setSubmitting(true);
    setFeedback(undefined);
    setStale(false);
    try {
      await (retry ? onRetryCommand : onCommand)(deliveryAttempt);
      setDeliveryUnknown(false);
      setAttempt(undefined);
      setFeedback(request.action === "cancel" ? "已提交取消请求。" : request.action === "accept" ? "Acceptance submitted." : "Rework submitted.");
      if (request.action === "rework") {
        setMessage("");
        onClearTarget();
      }
    } catch (cause) {
      setFeedback(cause instanceof Error ? cause.message : "Task command failed.");
      setStale(cause instanceof GatewayCommandError && cause.code === "stale_target");
      if (isUnknownDelivery(cause)) {
        setDeliveryUnknown(true);
      } else if (cause instanceof CommandAuthoritySupersededError) {
        return;
      } else {
        setDeliveryUnknown(false);
        setAttempt(undefined);
      }
    } finally {
      setSubmitting(false);
    }
  };
  const quote = issue ? `Argus · ${findingLocation(issue.finding)} · ${issue.finding.severity}\n${issue.finding.summary}\n评审 ID ${issue.reviewID}` : "";
  const feedbackMessage = quote ? [quote, message].filter(Boolean).join("\n\n") : reworkArtifact ? message : message.trim();
  const begin = (action: TaskCommandRequest["action"]) => {
    if (!target || attempt) return;
    if (action === "cancel") {
      if (!canCancel || confirmCancel !== target.revision) return;
      setConfirmCancel(undefined);
    }
    const request: TaskCommandRequest = {
      taskId: target.taskId,
      action,
      expectedTaskRevision: target.revision,
      idempotencyKey: newTaskIdempotencyKey(),
      ...(action === "rework" ? { message: feedbackMessage } : {}),
      ...(action === "rework" && reworkArtifact ? { targetArtifactId: reworkArtifact.artifact_id } : {}),
    };
    const deliveryAttempt = { request, workerSessionId: worker.worker_session_id };
    setAttempt(deliveryAttempt);
    void submit(deliveryAttempt);
  };
  const attemptAuthorized = Boolean(attempt && target &&
    attempt.workerSessionId === worker.worker_session_id &&
    attempt.request.taskId === target.taskId &&
    attempt.request.expectedTaskRevision === target.revision &&
    ((attempt.request.action === "accept" && canAccept) || (attempt.request.action === "rework" && canRework) ||
      (attempt.request.action === "cancel" && canCancel)));
  useEffect(() => {
    if (!deliveryUnknown || !attempt || attemptAuthorized) return;
    setDeliveryUnknown(false);
    setAttempt(undefined);
    setFeedback("Task authority changed. The previous retry is no longer valid.");
  }, [attempt, attemptAuthorized, deliveryUnknown]);
  if (!canAccept && !canRework && !canCancel) return null;
  return <div className="review-command">
    {canRework ? <>
      {reworkArtifact ? <div className="rework-target">
        {issue ? <div className="finding-quote">
          <details>
            <summary title={findingLocation(issue.finding)}>
              <strong>Argus</strong>
              <bdi>{issue.finding.path.split("/").at(-1)}</bdi>
              <span>{issue.finding.side === "old" ? "旧行" : "新行"} {issue.finding.line}</span>
            </summary>
            <div>{findingLocation(issue.finding)} · {issue.finding.severity}</div>
            <div>返工目标 <code>{reworkArtifact.artifact_id}</code></div>
            <div>评审 ID <code>{issue.reviewID}</code></div>
          </details>
          <div>{issue.finding.summary}</div>
        </div> : <span>返工目标 <strong>{reworkArtifact.label}</strong> · <code>{reworkArtifact.artifact_id}</code></span>}
        <button type="button" disabled={Boolean(attempt)} onClick={onClearTarget} aria-label="Clear">取消指定</button>
      </div> : null}
      <textarea ref={reworkEditor} aria-label="Request changes message" placeholder={issue ? "补充修改要求（可选）…" : reworkArtifact ? "描述这份产物需要修改的地方…" : "填写返工要求…"} value={message} disabled={Boolean(attempt)} onChange={(event) => setMessage(event.target.value)} />
    </> : null}
    <div className="review-actions">
      {canCancel && !attempt && (confirmCancel === target?.revision ? <>
        <button type="button" className="secondary-button" onClick={() => setConfirmCancel(undefined)}>保留任务</button>
        <button type="button" className="danger-button" disabled={submitting || mutationBlocked("cancel")} onClick={() => begin("cancel")}>确认取消任务</button>
      </> : <button type="button" className="secondary-button" disabled={submitting || mutationBlocked("cancel")} onClick={() => setConfirmCancel(target?.revision)}>取消任务</button>)}
      {canRework ? <button className="secondary-button" disabled={submitting || Boolean(attempt) || mutationBlocked("rework") || !feedbackMessage.trim()} aria-label="Request changes" onClick={() => begin("rework")}>要求返工</button> : null}
      {canAccept ? <button className="primary-button" disabled={submitting || Boolean(attempt) || mutationBlocked("accept")} aria-label="Accept" onClick={() => begin("accept")}><Check size={16} /> 验收</button> : null}
    </div>
    {feedback ? <p className="review-feedback" role={stale ? "alert" : "status"}>{feedback}
      {stale ? <button type="button" className="secondary-button" onClick={() => {
        void onStale().catch(() => setFeedback("Unable to refresh the delivery."));
      }}>刷新交付</button> : null}
    </p> : null}
    {attempt ? <div className="review-actions">
      <button
        type="button"
        className="secondary-button"
        disabled={submitting || !attemptAuthorized || retryBlocked(attempt)}
        onClick={() => void submit(attempt, true)}
      >Retry Task decision</button>
    </div> : null}
  </div>;
}

function runtimeHealthLabel(worker: WorkerDetailData): string {
  // Older snapshots used "Not started" both after cleanup and when the runtime lookup failed.
  if (worker.runtime_generation > 0 && worker.runtime_health === "Not started") return "Status unavailable";
  return worker.runtime_health;
}

function ExecutionStatus({ worker }: { worker: WorkerDetailData }) {
  const network = worker.network_profile
    ? `${humanStatus(worker.network_profile.id)} · ${humanStatus(worker.network_profile.enforcement_status)}`
    : undefined;
  const items = [
    ["Task", worker.task_status_label ?? canonicalTaskStatus(worker.task_status)],
    ["Run", worker.run_status],
    ["Turn", worker.turn_status],
    ["Recovery", worker.runtime_recovery?.status],
    ["Network", network],
  ].filter((item): item is [string, string] => Boolean(item[1]));
  if (items.length === 0) return null;
  return <div className="execution-status" aria-label="Execution status" role="status">{items.map(([label, status]) => (
    <span key={label}><small>{label}</small><strong>{humanStatus(status)}</strong></span>
  ))}</div>;
}

function canCancelLostTask(worker: WorkerDetailData, actions: ActionRef[]) {
  return worker.status === "lost" && worker.task_status === "waiting_user" && worker.run_status === "failed" &&
    worker.turn_status === "failed" && actions.some((action) => action.action === "task.cancel" &&
      action.target_id === worker.bound_task_id && action.expected_revision === worker.task_revision);
}

function RuntimeRecoveryStatus({ worker, sessionStatus }: { worker: WorkerDetailData; sessionStatus: string }) {
  if (sessionStatus === "lost" && worker.task_status === "cancelled") {
    return <section role="status" className="recovery-status">
      <strong>任务已取消</strong>
      <p>运行环境清理完成后，可在「运行诊断」中关闭会话，释放槽位。</p>
    </section>;
  }
  if (sessionStatus === "lost" && worker.task_status === "waiting_user" && worker.run_status === "failed") {
    return <section role="alert" aria-label="Worker 运行中断" className="recovery-status runtime_recovery_failed">
      <strong>Worker 运行中断，任务等待处理</strong>
      <p>本次执行已停止，不会自动重试。请先核对工具输出和已有改动，取消任务不会撤销已执行的操作。</p>
    </section>;
  }
  const recovery = worker.runtime_recovery;
  if (!recovery) return null;
  // A healthy replacement can still leave the interrupted turn's result unknown.
  const recovered = recovery.status === "runtime_recovered";
  if (recovered && (
    recovery.continuity_status !== "unproven" ||
    recovery.outcome_reason !== "recovery_continuity_unproven" ||
    recovery.replacement_generation !== worker.runtime_generation ||
    worker.waiting_user?.reason !== "worker_waiting_user"
  )) return null;
  const outcome = recovered ? "Turn result unknown" : recovery.outcome_reason && recoveryOutcome(recovery.outcome_reason);
  return <section
    aria-label="Runtime recovery"
    className={`recovery-status ${recovery.status}`}
    role={recovery.status === "runtime_recovery_failed" ? "alert" : "status"}
  >
    <div><strong>{humanStatus(recovery.status)}</strong><span>{humanStatus(recovery.phase)}</span></div>
    <p>Generation {recovery.failed_generation}{recovery.replacement_generation ? ` → ${recovery.replacement_generation}` : ""} · Attempt {recovery.attempt_count}/1 · Continuity {humanStatus(recovery.continuity_status)}</p>
    {recovered && <p>Check the interrupted turn for changes before repeating any action.</p>}
    <small>Evidence {new Date(recovery.evidence_at).toLocaleString()}{outcome ? ` · ${outcome}` : ""}</small>
  </section>;
}

function canonicalTaskStatus(status?: string): string | undefined {
  return status === "completed" ? "Accepted" : status;
}

function WaitingUser({ worker }: { worker: WorkerDetailData }) {
  const waiting = worker.waiting_user;
  if (!waiting) return null;
  // The wire message assumes a replacement even when fencing stopped recovery at 0/1.
  const message = waiting.reason === "runtime_recovery_failed"
    ? "Recovery stopped. Check whether earlier actions took effect before continuing."
    : waiting.message;
  return <section className="side-section attention-section">
    <div className="panel-title"><AlertCircle size={17} /><h2>Needs your input</h2></div>
    <p className="stage-copy">{message}</p>
    {waiting.reason === "subscription_login_required" && <SubscriptionLink />}
    <div className="reason-row"><span>{humanStatus(waiting.reason)}</span><small>{waiting.allowed_actions.map(humanStatus).join(" · ")}</small></div>
  </section>;
}

function humanStatus(value: string): string {
  return value.split("_").map((part) => part ? part[0].toUpperCase() + part.slice(1) : part).join(" ");
}

function recoveryOutcome(value: string): string {
  const outcomes: Record<string, string> = {
    agent_turn_deadline: "Agent turn deadline reached",
    preempted_by_backend_deadline: "Backend deadline took authority",
    recovery_continuity_unproven: "Runtime continuity could not be proven",
    replacement_environment_failed: "Replacement environment unavailable",
    replacement_first_heartbeat_timeout: "Replacement heartbeat timed out",
    replacement_health_failed: "Replacement health verification failed",
    replacement_identity_mismatch: "Replacement identity did not match",
    replacement_provision_failed: "Replacement provisioning failed",
    replacement_runtime_stable: "Replacement Runtime is stable",
    runtime_fencing_failed: "Failed Runtime fencing could not be proven",
    worker_session_absolute_expired: "Worker Session reached its absolute expiry",
  };
  return outcomes[value] ?? "Recovery details are unavailable";
}
