import { ArrowLeft, GitCommit, History, Search, ShieldAlert } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router";
import { readProject, readProjects, type ProjectDetail, type ProjectSummary } from "../../api/projectContracts";

export function ProjectsPage({ onNavigate }: { onNavigate: (href: string) => void }) {
  const [params, setParams] = useSearchParams();
  const [projects, setProjects] = useState<ProjectSummary[]>([]);
  const [selected, setSelected] = useState(params.get("project") ?? "");
  const [version, setVersion] = useState(params.get("version") ?? "");
  const [detail, setDetail] = useState<ProjectDetail>();
  const [query, setQuery] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    const nextProject = params.get("project") ?? "";
    const nextVersion = params.get("version") ?? "";
    if (nextProject !== selected) setSelected(nextProject);
    if (nextVersion !== version) setVersion(nextVersion);
  }, [params]);

  useEffect(() => {
    const controller = new AbortController();
    void readProjects(fetch, controller.signal).then((items) => {
      setProjects(items);
      if (!selected && items[0]) { setSelected(items[0].project_id); setParams({ project: items[0].project_id }, { replace: true }); }
    }).catch((cause) => { if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : "项目目录不可用"); });
    return () => controller.abort();
  }, []);

  useEffect(() => {
    if (!selected) return;
    const controller = new AbortController();
    setDetail(undefined);
    void readProject(fetch, selected, version || "current", controller.signal).then((value) => {
      setDetail(value);
      const nextVersion = version || value.versions.find((entry) => entry.current)?.version_id || value.versions[0]?.version_id || "";
      setVersion(nextVersion);
      if (params.get("project") !== selected || params.get("version") !== nextVersion) {
        setParams({ project: selected, version: nextVersion }, { replace: true });
      }
    }).catch((cause) => { if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : "版本记录不可用"); });
    return () => controller.abort();
  }, [selected, version]);

  const matches = useMemo(() => projects.filter((item) => `${item.name} ${item.project_id}`.toLowerCase().includes(query.trim().toLowerCase())), [projects, query]);
  const active = detail?.versions.find((item) => item.version_id === version) ?? detail?.versions.find((item) => item.current) ?? detail?.versions[0];
  const switchVersion = (value: string) => { setVersion(value); setParams({ project: selected, version: value }, { replace: false }); };

  return <main className="projects-page">
    <header className="projects-heading"><div><span className="eyebrow">PROJECTS</span><h2>项目</h2><p>从可信登记信息核对版本与验收规则，再决定是否发起下一次迭代。</p></div></header>
    {error ? <div className="project-callout" role="alert"><ShieldAlert size={18} /><span>{error}</span></div> : null}
    <div className="projects-layout">
      <aside className="project-directory"><label className="task-search"><Search size={16} /><input aria-label="搜索项目" placeholder="按名称或标识搜索" value={query} onChange={(event) => setQuery(event.currentTarget.value)} /></label><div className="project-list">{matches.map((item) => <button className={selected === item.project_id ? "project-list-item selected" : "project-list-item"} key={item.project_id} onClick={() => { setSelected(item.project_id); setVersion(""); setParams({ project: item.project_id }, { replace: false }); }}>{item.name}<small>{item.project_id} · {item.versions} 个版本</small></button>)}{matches.length === 0 ? <p className="project-empty">没有匹配的项目。确认名称、标识或目录权限。</p> : null}</div></aside>
      <section className="project-detail">{active ? <>
        <div className="project-title-row"><div><span className="eyebrow">{detail?.registered ? "已登记" : "未登记"}</span><h3>{detail?.name}</h3></div><select aria-label="切换版本" value={active.version_id} onChange={(event) => switchVersion(event.currentTarget.value)}>{detail?.versions.map((item) => <option key={item.version_id} value={item.version_id}>{item.short_commit} · {versionLabel(item)}</option>)}</select></div>
        <div className="project-status-strip"><span><strong>{active.iteration_ready ? (active.current ? "当前可迭代" : "可迭代") : "仅登记"}</strong><small>{active.iteration_ready ? (active.current ? "服务端已核实当前部署映射、提交和源码摘要" : "运维已配置并核实该版本的本地只读快照") : active.availability_reason}</small></span><button className="primary-button" disabled={!active.iteration_ready} onClick={() => onNavigate(`/tasks?project=${encodeURIComponent(detail!.project_id)}&version=${encodeURIComponent(active.version_id)}&digest=${encodeURIComponent(active.source_digest)}`)}>发起迭代</button></div>
        <dl className="project-facts"><div><dt>完整提交</dt><dd><code>{active.commit}</code><GitCommit size={14} /></dd></div><div><dt>源码摘要</dt><dd><code>{active.source_digest}</code></dd></div><div><dt>授权范围</dt><dd>{active.authorization_scope}</dd></div><div><dt>部署映射</dt><dd>{active.deployment}</dd></div><div><dt>必检项</dt><dd>{active.required_checks.join("、")}</dd></div><div><dt>自查上限</dt><dd>{active.max_checks}</dd></div></dl>
        <div className="project-history"><h4><History size={16} />最近任务</h4>{detail?.tasks.length ? detail.tasks.map((task) => <a href={task.detail_href} key={task.task_id}><span><strong>{task.title}</strong><small>{task.task_id} · {task.workspace_id} · {task.version_id}</small></span><em>{task.status}</em></a>) : <p>没有可确认归属的历史记录。无法按名称、Workspace 或时间推断任务归属。</p>}</div>
      </> : <div className="project-empty"><ArrowLeft size={20} /><p>选择项目后查看已登记版本与验收规则。</p><span>目录不可用时可从任务页继续使用现有建单能力。</span></div>}</section>
    </div>
  </main>;
}

function versionLabel(version: Pick<ProjectDetail["versions"][number], "current" | "iteration_ready">): string {
  if (!version.iteration_ready) return "仅登记";
  return version.current ? "当前可迭代" : "可迭代";
}
