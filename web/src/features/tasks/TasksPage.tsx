import { SubscriptionLink } from "../subscription/SubscriptionPage";
import { ChevronRight, Clock3, GitBranch, HardDrive, MessageSquare, Plus, Search, X } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { TaskIndexData, TaskListItem } from "../../api/contracts";
import { createTask, newTaskIdempotencyKey, readTaskCreateOptions, type CreateTaskRequest, type TaskCreateOptions } from "../../api/taskCommands";
import { isDefinitiveCommandFailure } from "../../api/workerCommands";
import { StatusBadge } from "../../components/ui/StatusBadge";

type TaskFilter = "active" | "completed" | "all";

export function TasksPage({
  data,
  mutationsEnabled = true,
  isMutationAuthorized = () => mutationsEnabled,
  onNavigate,
}: {
  data: TaskIndexData;
  isMutationAuthorized?: () => boolean;
  mutationsEnabled?: boolean;
  onNavigate: (href: string) => void;
}) {
  const [filter, setFilter] = useState<TaskFilter>("active");
  const [creating, setCreating] = useState(false);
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
        {creating ? <CreateTaskForm enabled={mutationsEnabled} isMutationAuthorized={isMutationAuthorized} onClose={() => {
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
  onClose,
}: {
  enabled: boolean;
  isMutationAuthorized: () => boolean;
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
  const optionsReady = Boolean(options?.agent_profiles.some((option) => option.id === profile));
  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!enabled || !isMutationAuthorized()) {
      setFeedback("Task creation is suspended until the projection is live.");
      return;
    }
    if (inFlight.current || !options || !optionsReady || !title.trim() || !goal.trim()) return;
    const request: CreateTaskRequest = unknownRequest ?? {
      idempotencyKey: newTaskIdempotencyKey(), title: title.trim(), goal: goal.trim(),
      agentProfileId: profile, acceptanceMode: "manual",
      workspace: {
        project_id: options.project_id, workspace_id: options.workspace_id,
        workspace_revision_id: options.workspace_revision_id,
      },
    };
    inFlight.current = true;
    setSubmitting(true);
    setFeedback(undefined);
    try {
      const result = await createTask(fetch, request);
      setUnknownRequest(undefined);
      const taskId = /^\/api\/v1\/views\/task_summary\/(task-[a-z0-9]+)$/.exec(result.view_ref ?? "")?.[1];
      setFeedback(taskId ? <>Task accepted. <code>{taskId}</code></>
        : "Task accepted. The live index will update when projection catches up.");
      setTitle("");
      setGoal("");
    } catch (cause) {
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
  const editingDisabled = !enabled || submitting || Boolean(unknownRequest);
  return <form className="create-task-form" aria-labelledby="create-task-heading" onSubmit={submit}>
    <header><strong id="create-task-heading">Create task</strong><button type="button" className="icon-button" aria-label="Close task form" disabled={submitting || Boolean(unknownRequest)} onClick={onClose}><X size={16} /></button></header>
    {options && <div className="task-workspace-revision">
      <GitBranch size={14} aria-hidden="true" />
      <span>工作区版本</span>
      <code>{options.workspace_revision_id}</code>
    </div>}
    <label>Title<input ref={titleInput} disabled={editingDisabled} required value={title} onChange={(event) => setTitle(event.target.value)} /></label>
    <label>Goal<textarea disabled={editingDisabled} required value={goal} onChange={(event) => setGoal(event.target.value)} /></label>
    <label>Agent<select disabled={editingDisabled || !optionsReady} value={profile} onChange={(event) => setProfile(event.target.value)}>
      {options?.agent_profiles.map((option) => <option key={option.id} value={option.id}>{option.label}</option>)}
    </select></label>
    {profile === "codex-native-subscription-v1" && <SubscriptionLink />}
    <footer>
      <span role="status">{feedback ?? (!enabled ? "Task creation is suspended until the projection is live."
        : optionsUnavailable ? "Task creation options are unavailable."
          : !options ? "Loading execution profiles…" : optionsReady ? "Manual acceptance" : "No execution profiles are available.")}</span>
      {optionsUnavailable ? <button type="button" className="secondary-button" onClick={() => {
        setOptionsUnavailable(false);
        setOptionsAttempt((value) => value + 1);
      }}>Reload profiles</button> : null}
      <button className="primary-button" disabled={!enabled || !optionsReady || submitting}>{submitting ? "Creating…" : unknownRequest ? "Retry creation" : "Create"}</button>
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
