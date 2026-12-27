import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { SessionCloseControl } from "./SessionCloseControl";

afterEach(() => { cleanup(); sessionStorage.clear(); vi.unstubAllGlobals(); });
const props = { session: "session-1", revision: 8, status: "interactive", enabled: true, refresh: async () => {}, onClosed: () => {} };
it.each(["lost response", "pending cleanup", "unknown conflict"])("retries %s with the original key after remount", async (failure) => {
  let sent = 0;
  const bodies: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
    if (init.method !== "POST") return Response.json({ worker_session_id: props.session, session_revision: 8, can_close: true });
    bodies.push(init.body);
    if (++sent === 1) {
      if (failure === "lost response") throw new Error("response lost");
      return failure === "pending cleanup" ? Response.json({code: "command_service_unavailable"}, {status: 503}) : new Response("incomplete", {status: 409});
    }
    return Response.json({ worker_session_id: props.session, closed_revision: 9 });
  }));
  const onClosed = vi.fn();
  const view = render(<SessionCloseControl {...props} onClosed={onClosed} />);
  fireEvent.click(await screen.findByRole("button", { name: "关闭会话" }));
  expect(bodies).toHaveLength(0);
  fireEvent.click(screen.getByRole("button", { name: "确认关闭" }));
  await screen.findByText("关闭结果待确认。重试将使用原请求。");
  expect(onClosed).not.toHaveBeenCalled();
  view.unmount();
  render(<SessionCloseControl {...props} onClosed={onClosed} status="closed" revision={10} />);
  fireEvent.click(await screen.findByRole("button", { name: "重试关闭" }));
  await screen.findByText("会话已关闭");
  expect(onClosed).toHaveBeenCalledExactlyOnceWith(props.session);
  expect(bodies).toHaveLength(2);
  expect(bodies[0]).toBe(bodies[1]);
  expect(JSON.parse(bodies[0])).toEqual({ expected_session_revision: 8, idempotency_key: expect.stringMatching(/^web-/) });
});
it.each([true, false])("checks closure of a lost Session against current server permission %s", async (can_close) => {
  const read = vi.fn().mockResolvedValue(Response.json({worker_session_id:props.session,session_revision:8,can_close}));
  vi.stubGlobal("fetch", read);
  const { act } = await import("@testing-library/react");
  await act(async () => { render(<SessionCloseControl {...props} status="lost" />); });
  expect(read).toHaveBeenCalledTimes(1);
  expect(Boolean(screen.queryByRole("button", {name:"关闭会话"}))).toBe(can_close);
});

it("withholds close when the server reports a different revision", async () => {
  vi.stubGlobal("fetch",vi.fn().mockResolvedValue(Response.json({worker_session_id:props.session,session_revision:9,can_close:true})));
  const { act } = await import("@testing-library/react");
  await act(async () => { render(<SessionCloseControl {...props} />); });
  expect(screen.queryByRole("button",{name:"关闭会话"})).toBeNull();
});

it("checks eligibility again without retaining an unsubmitted confirmation", async () => {
  const read = vi.fn(async () => Response.json({
    worker_session_id: props.session, session_revision: props.revision, can_close: true,
  }));
  vi.stubGlobal("fetch", read);
  const view = render(<SessionCloseControl {...props} enabled={false} />);
  expect(read).not.toHaveBeenCalled();
  view.rerender(<SessionCloseControl {...props} />);
  fireEvent.click(await screen.findByRole("button", { name: "关闭会话" }));
  expect(screen.getByRole("button", { name: "确认关闭" })).toBeVisible();
  view.rerender(<SessionCloseControl {...props} enabled={false} />);
  view.rerender(<SessionCloseControl {...props} />);
  expect(await screen.findByRole("button", { name: "关闭会话" })).toBeVisible();
  expect(screen.queryByRole("button", { name: "确认关闭" })).toBeNull();
  expect(read).toHaveBeenCalledTimes(2);
});

it("discards a definitively stale request and refreshes eligibility", async () => {
  const refresh = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => init.method === "POST"
    ? Response.json({ code: "stale_target" }, { status: 409 })
    : Response.json({ worker_session_id: props.session, session_revision: 8, can_close: true })));
  render(<SessionCloseControl {...props} refresh={refresh} />);
  fireEvent.click(await screen.findByRole("button", { name: "关闭会话" }));
  fireEvent.click(screen.getByRole("button", { name: "确认关闭" }));
  await screen.findByText("会话状态或关闭权限已变化，请核对后再操作。");
  expect(refresh).toHaveBeenCalled();
  expect(sessionStorage.getItem("worker-close/session-1")).toBeNull();
});
