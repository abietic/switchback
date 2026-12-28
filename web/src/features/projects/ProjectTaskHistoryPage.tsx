import { ArrowLeft, FileDiff, FileText } from "lucide-react";
import { useEffect, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router";
import { readProjectTask, type ProjectTaskDetail } from "../../api/projectContracts";

export function ProjectTaskHistoryPage() {
  const { projectId = "", taskId = "" } = useParams();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const [detail, setDetail] = useState<ProjectTaskDetail>();
  const [error, setError] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    void readProjectTask(fetch, projectId, taskId, controller.signal).then(setDetail).catch((cause) => { if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : "历史任务不可用"); });
    return () => controller.abort();
  }, [projectId, taskId]);
  return <main className="project-history-page">
    <button className="secondary-button" onClick={() => navigate(`/projects?project=${encodeURIComponent(projectId)}${detail?.version_id ? `&version=${encodeURIComponent(detail.version_id)}` : params.get("version") ? `&version=${encodeURIComponent(params.get("version")!)}` : ""}`)}><ArrowLeft size={15} />返回项目</button>
    {error ? <p role="alert" className="project-callout">{error}</p> : null}
    {detail ? <><header><span className="eyebrow">历史任务 · 只读</span><h2>{detail.title}</h2><p>{detail.task_id} · {detail.status}</p></header><dl className="project-facts"><div><dt>项目</dt><dd>{detail.project_id}</dd></div><div><dt>Workspace</dt><dd>{detail.workspace_id}</dd></div><div><dt>准确版本</dt><dd><code>{detail.version_id}</code></dd></div></dl><section className="project-history"><h4>冻结产物</h4>{detail.artifacts.length ? detail.artifacts.map((artifact) => <a href={artifact.href} key={artifact.artifact_id}><span>{artifact.type === "patch" ? <FileDiff size={15} /> : <FileText size={15} />}<strong>{artifact.type === "patch" ? "补丁" : "报告"} · {artifact.artifact_id}</strong><small>{artifact.worker_run_id} · {artifact.checksum}</small></span></a>) : <p>没有可见的冻结产物。</p>}</section></> : !error ? <p>正在读取已关闭任务…</p> : null}
  </main>;
}
