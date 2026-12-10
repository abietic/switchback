import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { SubscriptionPage } from "./SubscriptionPage";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
test("reconnects through the current user's route and displays only the official authorization link", async () => {
  const fetcher = vi.fn()
    .mockResolvedValueOnce(new Response(JSON.stringify({state: "connected"})))
    .mockResolvedValueOnce(new Response(JSON.stringify({state: "awaiting_authorization", user_code: "TEST-1234", url: "https://example.invalid/"})));
  vi.stubGlobal("fetch", fetcher);
  render(<SubscriptionPage />);
  fireEvent.click(await screen.findByRole("button", {name: "重新登录"}));
  expect(await screen.findByText("TEST-1234")).toBeVisible();
  expect(screen.getByRole("link", {name: "打开 Codex 授权页"})).toHaveAttribute("href", "https://auth.openai.com/codex/device");
  expect(fetcher.mock.calls[1][0]).toBe("/api/v1/subscription/reconnect");
  expect(fetcher.mock.calls[1][1]).toMatchObject({method:"POST", body:"{}", cache:"no-store"});
});
test("a malformed device challenge offers a retry", async () => {
  vi.stubGlobal("fetch",vi.fn().mockResolvedValue(new Response(JSON.stringify({state:"awaiting_authorization",user_code:"invalid challenge"}))));
  render(<SubscriptionPage />);
  expect(await screen.findByRole("button",{name:"刷新状态"})).toBeVisible();
  expect(screen.queryByRole("link")).toBeNull();
});
