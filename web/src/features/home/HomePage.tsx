import {
  ArrowRight,
  BotMessageSquare,
  Boxes,
  Clock3,
  HardDrive,
  PackageOpen,
} from "lucide-react";
import { Link } from "react-router";
import { StatusBadge } from "../../components/ui/StatusBadge";
import { ViewBoundary, viewBoundaryConnection } from "../../components/ui/ViewBoundary";
import { productionViews } from "../../projections/productionViewRegistry";
import { useFrontierView } from "../../state/useFrontierView";
import { adaptHome } from "./homeAdapter";

export function HomePage() {
  const { state, status, error, manualRetry } = useFrontierView(productionViews.home());

  const home = state.data ? adaptHome(state.data) : undefined;
  const hasData = Boolean(home);

  return (
    <ViewBoundary
      connection={viewBoundaryConnection({
        connection: state.connection,
        hasData,
        status,
      })}
      error={error}
      hasData={hasData}
      label="Home dashboard"
      onRetry={manualRetry}
      sync={state.sync}
    >
      {home ? <main className="home-page">
        <header className="home-hero">
          <svg className="contours" viewBox="0 0 800 240" preserveAspectRatio="none" aria-hidden="true">
            {Array.from({ length: 32 }, (_, i) => (
              <path key={i} transform={`translate(0 ${i * 6})`}
                d={`M0 185 C210 ${160 - i * 5} 220 ${-145 + i * 8} 400 5 S630 105 815 -130`} />
            ))}
          </svg>
          <div>
            <span>工作概览</span>
            <h2 aria-label="Current work, continuity, and delivery evidence">
              {home.attention.length ? <>有 {home.attention.length} 项任务等你处理</> : "当前没有待处理任务"}
            </h2>
            <p>最近更新 · {home.updatedAt}</p>
          </div>
          <Link className="primary-button" aria-label="Start Assistant conversation" to="/assistant">
            <BotMessageSquare aria-hidden="true" size={18} />
            发起对话
          </Link>
        </header>

        <div className="home-overview-grid">
          <section aria-labelledby="home-attention-title" className="home-section">
            <div className="home-section-heading">
              <h2 id="home-attention-title" aria-label="Needs your attention">待处理</h2>
              <Link to="/tasks" aria-label="View all tasks">全部任务 <ArrowRight aria-hidden="true" size={14} /></Link>
            </div>
            {home.attention.length === 0 ? (
              <EmptyCard
                actionHref="/tasks"
                actionLabel="Open task index"
                message="No tasks need your attention."
              />
            ) : (
              <div className="home-card-grid">
                {home.attention.map((task) => (
                  <Link className="home-card home-attention-card" key={task.taskId} to={task.href}>
                    <div className="home-card-meta">
                      <StatusBadge label={task.statusLabel} tone={task.statusTone} />
                      <time>{task.updatedAt}</time>
                    </div>
                    <strong>{task.title}</strong>
                    <span>{task.workspace} · {task.taskId}</span>
                    <small>打开任务 <ArrowRight aria-hidden="true" size={13} /></small>
                  </Link>
                ))}
              </div>
            )}
          </section>
          <aside aria-labelledby="home-capacity-title" className="home-capacity">
            <div className="panel-title">
              <HardDrive aria-hidden="true" size={17} />
              <h2 id="home-capacity-title" aria-label="Worker continuity capacity">会话容量</h2>
            </div>
            <div className="capacity-value">
              <strong>{home.capacity.used}</strong>
              <span>of {home.capacity.limit} sessions</span>
            </div>
            <div
              aria-label={`${home.capacity.percent}% capacity used`}
              aria-valuemax={Math.max(home.capacity.limit, home.capacity.used)}
              aria-valuemin={0}
              aria-valuenow={home.capacity.used}
              className="capacity-track"
              role="progressbar"
            >
              <span style={{ width: `${home.capacity.fillPercent}%` }} />
            </div>
            <p className={home.capacity.overBy > 0 ? "capacity-over" : undefined}>
              {home.capacity.percent}% used
              {home.capacity.overBy > 0 ? ` · ${home.capacity.overBy} over capacity` : ""}
            </p>
          </aside>
        </div>

        <section aria-labelledby="home-workers-title" className="home-section">
          <div className="home-section-heading">
            <h2 id="home-workers-title" aria-label="Recent Worker sessions">最近会话</h2>
          </div>
          {home.recentWorkers.length === 0 ? (
            <EmptyCard
              actionHref="/tasks"
              actionLabel="Open task index"
              message="No recent Worker sessions."
            />
          ) : (
            <div className="home-list">
              {home.recentWorkers.map((worker) => (
                <Link className="home-list-row" key={worker.workerSessionId} to={worker.href}>
                  <span className="home-list-icon"><Boxes aria-hidden="true" size={16} /></span>
                  <span>
                    <strong>{worker.taskTitle ?? worker.workerSessionId}</strong>
                    <small>{worker.workerSessionId} · {worker.workspace}</small>
                  </span>
                  <span className="home-list-end">
                    <StatusBadge label={worker.statusLabel} tone={worker.statusTone} />
                    <small>generation {worker.runtimeGeneration} · {worker.updatedAt}</small>
                  </span>
                </Link>
              ))}
            </div>
          )}
        </section>

        <section aria-labelledby="home-deliveries-title" className="home-section">
          <div className="home-section-heading">
            <h2 id="home-deliveries-title" aria-label="Recent deliveries">最近交付</h2>
          </div>
          {home.deliveries.length === 0 ? (
            <EmptyCard
              actionHref="/tasks"
              actionLabel="Open task index"
              message="No recent deliveries."
            />
          ) : (
            <div className="home-delivery-list">
              {home.deliveries.map((delivery) => (
                <article className="home-delivery-row" key={delivery.taskId}>
                  <span className="home-list-icon"><PackageOpen aria-hidden="true" size={16} /></span>
                  <div>
                    <strong>{delivery.title}</strong>
                    <small>
                      {delivery.taskId} · {delivery.workspace} · {delivery.acceptanceMode} acceptance
                    </small>
                  </div>
                  <StatusBadge label={delivery.statusLabel} tone={delivery.statusTone} />
                  <div className="home-delivery-links">
                    {delivery.workerHref ? <Link to={delivery.workerHref}>Worker</Link> : null}
                    {delivery.artifacts.map((artifact) => (
                      <Link key={artifact.artifactId} to={artifact.href}>
                        {artifact.artifactType} {artifact.artifactId}
                      </Link>
                    ))}
                  </div>
                  <time><Clock3 aria-hidden="true" size={12} /> {delivery.updatedAt}</time>
                </article>
              ))}
            </div>
          )}
        </section>
      </main> : null}
    </ViewBoundary>
  );
}

function EmptyCard({
  actionHref,
  actionLabel,
  message,
}: {
  actionHref: string;
  actionLabel: string;
  message: string;
}) {
  return (
    <div className="home-empty">
      <p>{message}</p>
      <Link to={actionHref}>{actionLabel}</Link>
    </div>
  );
}
