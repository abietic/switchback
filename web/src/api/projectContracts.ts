import { requireArray, requireRecord, requireString, requireBoolean, requireNonNegativeInteger } from "./contracts";

export interface ProjectSummary { project_id: string; name: string; versions: number }
export interface ProjectVersion { version_id: string; short_commit: string; commit: string; source_digest: string; required_checks: string[]; max_checks: number; authorization_scope: string; deployment: string; registered: boolean; current: boolean; iteration_ready: boolean; snapshot_configured: boolean; availability_reason?: string }
export interface ProjectTask { task_id: string; title: string; workspace_id: string; version_id: string; status: string; updated_at: string; detail_href: string }
export interface ProjectDetail { project_id: string; name: string; registered: boolean; versions: ProjectVersion[]; tasks: ProjectTask[] }
export interface ProjectTaskDetail { task_id: string; title: string; project_id: string; workspace_id: string; version_id: string; status: string; updated_at: string; artifacts: { artifact_id: string; type: string; checksum: string; worker_run_id: string; report_key?: string; href: string }[] }

export async function readProjects(fetcher: typeof fetch, signal: AbortSignal): Promise<ProjectSummary[]> {
  const response = await fetcher("/api/v1/projects", { signal, cache: "no-store" });
  if (!response.ok) throw new Error(response.status === 503 ? "项目目录不可用。请联系管理员配置可信 review-projects 目录；现有建单仍可用。" : "无权查看项目目录或项目不存在。");
  const data = requireRecord(await response.json(), "project list");
  return requireArray(data.projects, "projects").map((value) => { const item = requireRecord(value, "project"); return { project_id: requireString(item.project_id, "project id"), name: requireString(item.name, "project name"), versions: requireNonNegativeInteger(item.versions, "project versions") }; });
}

export async function readProject(fetcher: typeof fetch, project: string, version: string, signal: AbortSignal): Promise<ProjectDetail> {
  const response = await fetcher(`/api/v1/projects/${encodeURIComponent(project)}/versions/${encodeURIComponent(version)}`, { signal, cache: "no-store" });
  if (!response.ok) throw new Error(response.status === 403 ? "当前身份无权查看这个项目。" : response.status === 503 ? "项目历史暂时不可用，请稍后重试；原建单能力仍可用。" : "版本记录不可用，请返回项目列表后重试。");
  const data = requireRecord(await response.json(), "project detail");
  return { project_id: requireString(data.project_id, "project id"), name: requireString(data.name, "project name"), registered: requireBoolean(data.registered, "registered"), versions: requireArray(data.versions, "versions").map(parseVersion), tasks: requireArray(data.tasks, "tasks").map(parseTask) };
}
export async function readProjectTask(fetcher: typeof fetch, project: string, task: string, signal: AbortSignal): Promise<ProjectTaskDetail> {
  const response = await fetcher(`/api/v1/projects/${encodeURIComponent(project)}/tasks/${encodeURIComponent(task)}`, { signal, cache: "no-store" });
  if (!response.ok) throw new Error(response.status === 403 ? "当前身份无权查看这个任务。" : "历史任务不可用，请返回项目详情重试。");
  const data = requireRecord(await response.json(), "project task detail");
  return { task_id: requireString(data.task_id, "task id"), title: requireString(data.title, "task title"), project_id: requireString(data.project_id, "project id"), workspace_id: requireString(data.workspace_id, "workspace id"), version_id: requireString(data.version_id, "version id"), status: requireString(data.status, "task status"), updated_at: requireString(data.updated_at, "task updated"), artifacts: requireArray(data.artifacts, "artifacts").map((value) => { const item = requireRecord(value, "artifact"); return { artifact_id: requireString(item.artifact_id, "artifact id"), type: requireString(item.type, "artifact type"), checksum: requireString(item.checksum, "artifact checksum"), worker_run_id: requireString(item.worker_run_id, "worker run id"), report_key: typeof item.report_key === "string" ? item.report_key : undefined, href: requireString(item.href, "artifact href") }; }) };
}

function parseVersion(value: unknown): ProjectVersion { const item = requireRecord(value, "version"); return { version_id: requireString(item.version_id, "version id"), short_commit: requireString(item.short_commit, "short commit"), commit: requireString(item.commit, "commit"), source_digest: requireString(item.source_digest, "source digest"), required_checks: requireArray(item.required_checks, "required checks").map((v) => requireString(v, "check")), max_checks: requireNonNegativeInteger(item.max_checks, "max checks"), authorization_scope: requireString(item.authorization_scope, "authorization scope"), deployment: requireString(item.deployment, "deployment"), registered: requireBoolean(item.registered, "registered"), current: requireBoolean(item.current, "current"), iteration_ready: requireBoolean(item.iteration_ready, "iteration ready"), snapshot_configured: requireBoolean(item.snapshot_configured, "snapshot configured"), availability_reason: typeof item.availability_reason === "string" ? item.availability_reason : undefined }; }
function parseTask(value: unknown): ProjectTask { const item = requireRecord(value, "task"); return { task_id: requireString(item.task_id, "task id"), title: requireString(item.title, "task title"), workspace_id: requireString(item.workspace_id, "workspace id"), version_id: requireString(item.version_id, "version id"), status: requireString(item.status, "task status"), updated_at: requireString(item.updated_at, "task updated"), detail_href: requireString(item.detail_href, "task href") }; }
