import { SubscriptionLink } from "../subscription/SubscriptionPage";
import { ChevronRight, Clock3, GitBranch, HardDrive, MessageSquare, Plus, Search, X } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { TaskIndexData, TaskListItem } from "../../api/contracts";
import { createTask, newTaskIdempotencyKey, readTaskCreateOptions, type CreateTaskRequest, type TaskCreateOptions } from "../../api/taskCommands";
import { GatewayCommandError, isDefinitiveCommandFailure } from "../../api/workerCommands";
import { StatusBadge } from "../../components/ui/StatusBadge";

type TaskFilter = "active" | "completed" | "all";

export function TasksPage({
  data,
  mutationsEnabled = true,
  isMutationAuthorized = () => mutationsEnabled,
  iterationTarget,
  iterationTargetError,
  onNavigate,
}: {
  data: TaskIndexData;
  isMutationAuthorized?: () => boolean;
  mutationsEnabled?: boolean;
  iterationTarget?: { project_id: string; workspace_revision_id: string; source_digest: string };
  iterationTargetError?: string;
  onNavigate: (href: string) => void;
}) {
  const [filter, setFilter] = useState<TaskFilter>("active");
  const [creating, setCreating] = useState(Boolean(iterationTarget || iterationTargetError));
  const createButton = useRef<HTMLButtonElement>(null);
  const [query, setQuery] = useState("");
  const tasks = useMemo(() => {
    const term = query.trim().toLowerCase();
    return data.tasks.filter((task) => matchesFilter(task, filter) && (!term ||
      [task.title, task.task_id, task.workspace, task.worker_session_id].some(
        (value) => value?.toLowerCase().includes(term),
      )));
  }, [data.tasks, filter, query]);
  const percent = data.capacity.limit > 0
    ? Math.round(data.capacity.used / data.capacity.limit * 100)
    : 0;
  const fillPercent = Math.min(100, Math.max(0, percent));
  const overBy = Math.max(0, data.capacity.used - data.capacity.limit);
  useEffect(() => {
    if (iterationTarget || iterationTargetError) setCreating(true);
  }, [iterationTarget, iterationTargetError]);
  return (
    <main className="task-layout">
      <section className="task-table-section">
        <header className="task-heading">
          <h2>任务列表 <span>{tasks.length}</span></h2>
          <div className="toolbar-actions">
            <button className="icon-button" title="发起对话" aria-label="Start Assistant conversation" onClick={() => onNavigate("/assistant")}>
              <MessageSquare size={18} />
            </button>
            <button ref={createButton} className="primary-button" aria-label="Create task" aria-expanded={creating}
              disabled={!mutationsEnabled || creating} onClick={() => setCreating(true)}>
              <Plus size={16} aria-hidden="true" /> 创建任务
            </button>
          </div>
        </header>
        <div className="section-toolbar">
          <div className="segmented" aria-label="Task filter">
            {(["active", "completed", "all"] as const).map((item) => (
              <button key={item} aria-pressed={filter === item} aria-label={titleCase(item)}
                className={filter === item ? "selected" : ""} onClick={() => setFilter(item)}>
                {{ active: "未结束", completed: "已结束", all: "全部" }[item]}
              </button>
            ))}
          </div>
          <label className="task-search">
            <Search size={16} aria-hidden="true" />
            <input type="search" aria-label="搜索任务" placeholder="搜索任务、工作区或会话" value={query}
              onChange={(event) => setQuery(event.currentTarget.value)} />
          </label>
        </div>
        {creating ? <CreateTaskForm enabled={mutationsEnabled} isMutationAuthorized={isMutationAuthorized} iterationTarget={iterationTarget} iterationTargetError={iterationTargetError}
          tasks={data.tasks} onNavigate={onNavigate} onClose={() => {
          setCreating(false);
          requestAnimationFrame(() => createButton.current?.focus());
        }} /> : null}
        <div className="task-table-scroll">
          <table className="task-table" aria-label="Tasks">
            <thead>
              <tr className="task-row task-header">
                <th scope="col">Task</th>
                <th scope="col">Status</th>
                <th scope="col">Workspace</th>
                <th scope="col">Updated</th>
                <th scope="col">Worker</th>
              </tr>
            </thead>
            <tbody>
              {tasks.map((task) => (
                <tr className="task-row task-data-row" key={task.task_id}>
                  <td><span className="task-title"><strong>{task.title}</strong><small>{task.task_id}</small></span></td>
                  <td><StatusBadge label={task.status} tone={task.status_tone} /></td>
                  <td><span className="workspace-cell"><GitBranch aria-hidden="true" size={14} /> {task.workspace}</span></td>
                  <td><span className="muted"><Clock3 aria-hidden="true" size={14} /> <time dateTime={task.updated_at} title={task.updated_at}>{formatUpdated(task.updated_at)}</time></span></td>
                  <td className="task-worker-cell">
                    {task.worker_session_id ? (
                      <button
                        aria-label={`Open Worker ${task.worker_session_id} for ${task.title}`}
                        className="task-worker-action"
                        onClick={() => onNavigate(`/workers/${task.worker_session_id}`)}
                      >
                        <ChevronRight aria-hidden="true" size={16} />
                      </button>
                    ) : <span className="visually-hidden">No Worker assigned</span>}
                  </td>
                </tr>
              ))}
              {tasks.length === 0 ? <tr><td className="task-empty" colSpan={5}>No tasks match this view.</td></tr> : null}
            </tbody>
          </table>
        </div>
      </section>
      <aside className="capacity-panel">
        <div className="panel-title"><HardDrive size={17} /><h2 aria-label="Worker capacity">会话容量</h2></div>
        <div className="capacity-value"><strong>{data.capacity.used}</strong><span>of {data.capacity.limit} sessions</span></div>
        <div
          aria-label={`${percent}% capacity used`}
          aria-valuemax={Math.max(data.capacity.limit, data.capacity.used)}
          aria-valuemin={0}
          aria-valuenow={data.capacity.used}
          className="capacity-track"
          role="progressbar"
        >
          <span style={{ width: `${fillPercent}%` }} />
        </div>
        <p className={overBy > 0 ? "capacity-over" : undefined}>
          {percent}%{overBy > 0 ? ` · ${overBy} over capacity` : ""}
        </p>
      </aside>
    </main>
  );
}

function CreateTaskForm({
  enabled,
  isMutationAuthorized,
  tasks,
  iterationTarget,
  iterationTargetError,
  onNavigate,
  onClose,
}: {
  enabled: boolean;
  isMutationAuthorized: () => boolean;
  tasks: TaskListItem[];
  iterationTarget?: { project_id: string; workspace_revision_id: string; source_digest: string };
  iterationTargetError?: string;
  onNavigate: (href: string) => void;
  onClose: () => void;
}) {
  const [title, setTitle] = useState("");
  const [goal, setGoal] = useState("");
  const [profile, setProfile] = useState("");
  const [options, setOptions] = useState<TaskCreateOptions>();
  const [optionsUnavailable, setOptionsUnavailable] = useState(false);
  const [optionsAttempt, setOptionsAttempt] = useState(0);
  const [feedback, setFeedback] = useState<React.ReactNode>();
  const [submitting, setSubmitting] = useState(false);
  const inFlight = useRef(false);
  const [unknownRequest, setUnknownRequest] = useState<CreateTaskRequest>();
  const [acceptedTaskId, setAcceptedTaskId] = useState<string>();
  const [targetConfirmed, setTargetConfirmed] = useState(!iterationTarget);
  const [targetInvalidated, setTargetInvalidated] = useState(false);
  const titleInput = useRef<HTMLInputElement>(null);
  useEffect(() => { titleInput.current?.focus(); }, []);
  useEffect(() => {
    const controller = new AbortController();
    void readTaskCreateOptions(fetch, controller.signal).then((result) => {
      if (controller.signal.aborted) return;
      setOptions(result);
      setProfile(result.agent_profiles[0]?.id ?? "");
    }).catch(() => {
      if (!controller.signal.aborted) setOptionsUnavailable(true);
    });
    return () => controller.abort();
  }, [optionsAttempt]);
  const targetIdentity = iterationTarget
    ? `${iterationTarget.project_id}\u0000${iterationTarget.workspace_revision_id}\u0000${iterationTarget.source_digest}`
    : undefined;
  useEffect(() => {
    setTargetInvalidated(false);
    setTargetConfirmed(!iterationTarget);
  }, [targetIdentity, iterationTargetError]);
  const optionsReady = Boolean(options?.agent_profiles.some((option) => option.id === profile));
  // create-options describes the legacy default only. An iteration target is
  // authoritative when it came from the project page; the Backend rechecks it
  // against the actor and catalog at submit time.
  const targetMatchesOptions = !iterationTarget || Boolean(options && options.workspace_id);
  const targetBlocked = Boolean(iterationTargetError || targetInvalidated || (iterationTarget && options && !targetMatchesOptions));
  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!enabled || !isMutationAuthorized()) {
      setFeedback("Task creation is suspended until the projection is live.");
      return;
    }
    if (inFlight.current || !options || !optionsReady || !title.trim() || !goal.trim() || !targetConfirmed || targetBlocked) return;
    const request: CreateTaskRequest = unknownRequest ?? {
      idempotencyKey: newTaskIdempotencyKey(), title: title.trim(), goal: goal.trim(),
      agentProfileId: profile, acceptanceMode: "manual",
      workspace: {
        project_id: iterationTarget?.project_id ?? options.project_id, workspace_id: options.workspace_id,
        workspace_revision_id: iterationTarget?.workspace_revision_id ?? options.workspace_revision_id,
        ...(iterationTarget ? { source_digest: iterationTarget.source_digest } : {}),
      },
    };
    inFlight.current = true;
    setSubmitting(true);
    setAcceptedTaskId(undefined);
    setFeedback(undefined);
    try {
      const result = await createTask(fetch, request);
      setUnknownRequest(undefined);
      const taskId = taskIdFromViewRef(result.view_ref);
      setAcceptedTaskId(taskId);
      setFeedback(taskId ? undefined
        : "Task accepted, but the receipt did not include a trusted task ID. Waiting without choosing a target.");
      setTitle("");
      setGoal("");
    } catch (cause) {
      if (cause instanceof GatewayCommandError && cause.code === "target_unavailable" && iterationTarget) {
        setUnknownRequest(undefined);
        setTargetConfirmed(false);
        setTargetInvalidated(true);
        setFeedback("项目权限或快照已变化，请返回项目页重新选择版本后再试。");
        return;
      }
      if (isDefinitiveCommandFailure(cause)) {
        setUnknownRequest(undefined);
        setFeedback(cause instanceof Error ? cause.message : "Task creation failed.");
      } else {
        setUnknownRequest(request);
        setFeedback("Creation could not be confirmed. Retry the same request to avoid creating a duplicate.");
      }
    } finally {
      inFlight.current = false;
      setSubmitting(false);
    }
  };
  const editingDisabled = !enabled || submitting || Boolean(unknownRequest) || targetInvalidated;
  const acceptedTask = acceptedTaskId
    ? tasks.find((task) => task.task_id === acceptedTaskId)
    : undefined;
  return <form className="create-task-form" aria-labelledby="create-task-heading" onSubmit={submit}>
    <header><strong id="create-task-heading">Create task</strong><button type="button" className="icon-button" aria-label="Close task form" disabled={submitting || Boolean(unknownRequest)} onClick={onClose}><X size={16} /></button></header>
    {options && !iterationTargetError && <dl className="task-create-context" role="group" aria-label="Task creation context">
      <div><dt>项目</dt><dd>{iterationTarget?.project_id ?? options.project_id}</dd></div>
      <div><dt>工作区</dt><dd>{options.workspace_id}</dd></div>
      <div className="task-create-revision"><dt>完整版本</dt><dd><code>{iterationTarget?.workspace_revision_id ?? options.workspace_revision_id}</code></dd></div>
      {iterationTarget ? <div><dt>源码摘要</dt><dd><code>{iterationTarget.source_digest}</code></dd></div> : null}
      <div><dt>当前执行器</dt><dd>{options.agent_profiles.find((option) => option.id === profile)?.label ?? profile}</dd></div>
      <div><dt>人工验收</dt><dd>交付后由用户手动验收</dd></div>
    </dl>}
    {iterationTarget ? <label className="task-target-confirm"><input type="checkbox" disabled={targetInvalidated} checked={targetConfirmed} onChange={(event) => setTargetConfirmed(event.currentTarget.checked)} />我确认按上述项目、Workspace、完整提交和源码摘要创建</label> : null}
    {iterationTargetError ? <p role="alert">{iterationTargetError}</p> : null}
    {iterationTarget && options && !targetMatchesOptions ? <p role="alert">所选目标与服务端 create-options 不一致，不能回落到默认项目或版本；请返回项目页重新选择。</p> : null}
    <label>Title<input ref={titleInput} disabled={editingDisabled} required value={title} onChange={(event) => setTitle(event.target.value)} /></label>
    <label>Goal<textarea disabled={editingDisabled} required value={goal} onChange={(event) => setGoal(event.target.value)} /></label>
    <label>Agent<select disabled={editingDisabled || !optionsReady} value={profile} onChange={(event) => setProfile(event.target.value)}>
      {options?.agent_profiles.map((option) => <option key={option.id} value={option.id}>{option.label}</option>)}
    </select></label>
    {profile === "codex-native-subscription-v1" && <SubscriptionLink />}
    <section className="task-create-result" role="status" aria-label="Task creation status">
      {acceptedTaskId ? <>
        <div className="task-create-identity"><span>本次任务</span><code>{acceptedTaskId}</code></div>
        <div className="task-create-progress"><span>当前进度</span>
          {acceptedTask
            ? <StatusBadge label={acceptedTask.status} tone={acceptedTask.status_tone} />
            : <strong>等待任务投影同步</strong>}
        </div>
        {!acceptedTask ? <p>任务已受理，正在等待任务投影同步…</p>
          : acceptedTask.status === "queued" && !acceptedTask.worker_session_id
            ? <p>任务已进入列表，正在等待分配 Worker…</p> : null}
      </> : <p>{feedback ?? (targetBlocked ? "当前迭代目标未通过服务端选项核对。" : !enabled ? "Task creation is suspended until the projection is live."
        : optionsUnavailable ? "Task creation options are unavailable."
          : !options ? "Loading execution profiles…" : optionsReady ? "Manual acceptance" : "No execution profiles are available.")}</p>}
    </section>
    {acceptedTask?.worker_session_id ? <button type="button" className="secondary-button task-create-open"
      onClick={() => onNavigate(`/workers/${acceptedTask.worker_session_id}`)}>
      打开工作台 <ChevronRight size={16} aria-hidden="true" />
    </button> : null}
    <footer>
      {optionsUnavailable ? <button type="button" className="secondary-button" onClick={() => {
        setOptionsUnavailable(false);
        setOptionsAttempt((value) => value + 1);
      }}>Reload profiles</button> : null}
      <button className="primary-button" disabled={!enabled || !optionsReady || submitting || !targetConfirmed || targetBlocked}>{submitting ? "Creating…" : unknownRequest ? "Retry creation" : "Create"}</button>
    </footer>
  </form>;
}

function formatUpdated(timestamp: string) {
  const date = new Date(timestamp);
  return Number.isNaN(date.valueOf()) ? timestamp : date.toLocaleString("zh-CN", {
    year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false,
  });
}

function matchesFilter(task: TaskListItem, filter: TaskFilter): boolean {
  if (filter === "all") return true;
  const terminal = ["completed", "failed", "cancelled"].includes(task.status.toLowerCase());
  return filter === "completed" ? terminal : !terminal;
}

function titleCase(value: string): string {
  return value[0].toUpperCase() + value.slice(1);
}

function taskIdFromViewRef(viewRef: string | undefined): string | undefined {
  return /^\/api\/v1\/views\/task_summary\/(task-[a-z0-9]+(?:-[a-z0-9]+)*)$/.exec(viewRef ?? "")?.[1];
}
