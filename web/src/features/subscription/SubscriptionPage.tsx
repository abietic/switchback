import { useEffect, useRef, useState } from "react";

const endpoint = "/api/v1/subscription";
const deviceURL = "https://auth.openai.com/codex/device";
const labels = {
  loading: "正在读取登录状态…",
  disconnected: "尚未连接 Codex。",
  connected: "当前用户已有 Codex 登录。",
  starting: "正在申请设备码…",
  awaiting_authorization: "请在授权页面输入设备码，并使用你自己的账号登录。",
  busy: "本账号正在使用中。等当前操作完成后再试。",
  failed: "本次授权未完成，可以重新发起。",
  unavailable: "账号连接服务暂不可用。",
} as const;
type State = keyof typeof labels;
type View = {state: State; user_code?: string};

export function SubscriptionLink() {
  const [available, setAvailable] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    fetch(endpoint, {method: "HEAD", cache: "no-store", signal: controller.signal})
      .then(r => setAvailable(r.ok && r.headers.get("X-Switchback-Account") === "available"))
      .catch(() => {});
    return () => controller.abort();
  }, []);
  return available ? <a href="/subscription">管理我的 Codex 订阅</a> : null;
}

export function SubscriptionPage() {
  const [view, setView] = useState<View>({state: "loading"});
  const [request, setRequest] = useState<"status" | "connect" | "reconnect">("status");
  const [attempt, setAttempt] = useState(0);
  const pending = useRef(false);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    async function update(action: typeof request) {
      try {
        const options: RequestInit = {signal: controller.signal, cache: "no-store"};
        if (action !== "status") Object.assign(options, {method: "POST", headers: {"Content-Type": "application/json"}, body: "{}"});
        const response = await fetch(action === "status" ? endpoint : endpoint + "/" + action, options);
        const data = await response.json() as View;
        if (!response.ok || !Object.prototype.hasOwnProperty.call(labels, data.state)) throw Error();
        if (data.state === "awaiting_authorization" && (typeof data.user_code !== "string" || !/^[A-Z0-9-]{6,24}$/.test(data.user_code))) throw Error();
        if (controller.signal.aborted) return;
        setView(data);
        if (data.state === "starting" || data.state === "awaiting_authorization") {
          timer = setTimeout(() => { void update("status"); }, 1500);
        } else {
          pending.current = false;
        }
      } catch {
        if (!controller.signal.aborted) {
          setView({state: "unavailable"});
          pending.current = false;
        }
      }
    }
    void update(request);
    return () => { controller.abort(); clearTimeout(timer); };
  }, [request, attempt]);
  function perform(action: typeof request) {
    if (pending.current) return;
    pending.current = true;
    setView({state: "loading"});
    setRequest(action);
    setAttempt(n => n+1);
  }
  const {state} = view;
  return <main className="capacity-panel">
    <h2>我的 Codex 登录</h2>
    <p role="status">{labels[state]}</p>
    {state === "awaiting_authorization" && <p>设备码 <code>{view.user_code}</code>　<a href={deviceURL} rel="noopener noreferrer" target="_blank">打开 Codex 授权页</a></p>}
    {state === "connected" && <button className="secondary-button" onClick={() => perform("reconnect")}>重新登录</button>}
    {(state === "disconnected" || state === "failed") && <button className="primary-button" onClick={() => perform("connect")}>连接 Codex</button>}
    {(state === "busy" || state === "unavailable") && <button className="secondary-button" onClick={() => perform("status")}>刷新状态</button>}
  </main>;
}
