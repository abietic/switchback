import { useEffect, useRef, useState } from "react";
import { newCommandIdempotencyKey } from "../../../api/workerCommands";

interface Attempt { revision: number; key: string }

function savedAttempt(name: string): Attempt | undefined {
  try {
    const value = JSON.parse(sessionStorage.getItem(name) ?? "null");
    if (Number.isSafeInteger(value?.revision) && value.revision > 0 && typeof value.key === "string" && value.key.startsWith("web-")) return value;
  } catch { /* A tab may have no storage access. */ }
}

function remember(name: string, attempt?: Attempt) {
  try {
    if (attempt) sessionStorage.setItem(name, JSON.stringify(attempt));
    else sessionStorage.removeItem(name);
  } catch { /* The mounted control still retains the request for a retry. */ }
}

export function SessionCloseControl({ session, revision, status, enabled, refresh, onClosed }: {
  session: string; revision: number; status: string; enabled: boolean; refresh: () => Promise<void>;
  onClosed: (session: string) => void;
}) {
  const path = `/api/v1/worker-sessions/${encodeURIComponent(session)}/close`;
  const storage = `worker-close/${session}`;
  const [attempt, setAttempt] = useState(() => savedAttempt(storage));
  const [allowed, setAllowed] = useState<number>();
  const [confirm, setConfirm] = useState<number>();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [refreshCount, setRefreshCount] = useState(0);
  const [readFailed, setReadFailed] = useState(false);
  const submitting = useRef(false);
  const eligibleState = status === "idle" || status === "interactive" || status === "lost";
  useEffect(() => {
    setAllowed(undefined);
    setReadFailed(false);
    if (!enabled) setConfirm(undefined);
    if (!eligibleState || !enabled || attempt) return;
    const controller = new AbortController();
    void (async () => {
      try {
        const res = await fetch(path, { cache: "no-store", signal: controller.signal });
        if (!res.ok) throw new Error();
        const result = await res.json();
        if (!controller.signal.aborted && result.worker_session_id === session && result.session_revision === revision && result.can_close === true) setAllowed(revision);
      } catch {
        if (!controller.signal.aborted) setReadFailed(true);
      }
    })();
    return () => controller.abort();
  }, [path, session, revision, eligibleState, enabled, attempt, refreshCount]);

  async function submit() {
    if (submitting.current || !enabled || (!attempt && (confirm !== revision || allowed !== revision))) return;
    submitting.current = true;
    setBusy(true);
    const request = attempt ?? { revision, key: newCommandIdempotencyKey() };
    setAttempt(request);
    remember(storage, request);
    setMessage("");
    try {
      const res = await fetch(path, { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ expected_session_revision: request.revision, idempotency_key: request.key }) });
      const result = await res.json().catch(() => undefined);
      const conflict = res.status === 409 && (result?.code === "stale_target" || result?.code === "command_conflict");
      if ([400, 403, 404, 415].includes(res.status) || conflict) {
        remember(storage);
        setAttempt(undefined);
        setConfirm(undefined);
        setAllowed(undefined);
        setMessage("会话状态或关闭权限已变化，请核对后再操作。");
        setRefreshCount(n => n + 1);
        void refresh().catch(() => {});
        return;
      }
      if (!res.ok || result?.worker_session_id !== session || result?.closed_revision !== request.revision + 1) throw new Error();
      remember(storage);
      setAttempt(undefined);
      onClosed(session);
      void refresh().catch(() => {});
    } catch {
      setMessage("关闭结果待确认。重试将使用原请求。");
    } finally {
      submitting.current = false;
      setBusy(false);
    }
  }

  if (busy) return <p role="status" className="session-close-control">正在关闭会话…</p>;
  if (attempt) return <div className="session-close-control">
    <span role="status">{message || "关闭请求待确认。"}</span>
    <button className="secondary-button" type="button" disabled={!enabled} onClick={submit}>重试关闭</button>
  </div>;
  if (status === "closed") return <p role="status" className="session-close-control">会话已关闭</p>;
  if (readFailed) return <button className="secondary-button" type="button" onClick={() => setRefreshCount(n => n + 1)}>重新检查关闭权限</button>;
  if (!enabled || allowed !== revision) return message ? <p role="status">{message}</p> : null;
  return <div className="session-close-control">
    {message && <span role="status">{message}</span>}
    {confirm === revision ? <>
      <span>关闭后将释放会话槽位，交付报告和审核回执仍可查看。</span>
      <button type="button" className="secondary-button" onClick={() => setConfirm(undefined)}>取消</button>
      <button type="button" className="secondary-button" onClick={submit}>确认关闭</button>
    </> : <button type="button" className="secondary-button" onClick={() => setConfirm(revision)}>关闭会话</button>}
  </div>;
}
