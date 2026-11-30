import { act, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { SandboxedWidgetFrame } from "./SandboxedWidgetFrame";

it("accepts only bounded resize and draft messages from its own opaque frame", () => {
  const draft = vi.fn();
  render(<SandboxedWidgetFrame title="Test widget" trustedBody="<p>Local fixture</p>" onDraftRework={draft} />);
  const frame = screen.getByTitle<HTMLIFrameElement>("Test widget");
  expect(frame).toHaveAttribute("sandbox", "allow-scripts");
  const send = (method: string, params: object, options: MessageEventInit = {}) => {
    act(() => window.dispatchEvent(new MessageEvent("message", {
      origin: "null", source: frame.contentWindow,
      data: { jsonrpc: "2.0", method, params }, ...options,
    })));
  };
  send("ui/pinRework", { draft: "Wrong sender" }, { source: window });
  send("ui/pinRework", { draft: "Wrong origin" }, { origin: location.origin });
  send("task.accept", { draft: "Never a decision" });
  send("ui/pinRework", { draft: "x".repeat(2001) });
  expect(draft).not.toHaveBeenCalled();
  send("ui/resize", { height: 90000 });
  expect(frame.style.height).toBe("720px");
  send("ui/pinRework", { draft: " Check the inputs " });
  expect(draft).toHaveBeenCalledExactlyOnceWith("Check the inputs");
});
