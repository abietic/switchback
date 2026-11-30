import { useEffect, useRef, useState } from "react";

const sandboxPolicy = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'";

interface WidgetProps {
  title: string;
  // Phase 1 only mounts host-owned templates. The Artifact contract supplies no widget HTML.
  trustedBody: string;
  onDraftRework?: (draft: string) => void;
}

export function SandboxedWidgetFrame({ title, trustedBody, onDraftRework }: WidgetProps) {
  const frame = useRef<HTMLIFrameElement>(null);
  const [height, setHeight] = useState(180);
  useEffect(() => {
    const receive = (event: MessageEvent<unknown>) => {
      const child = frame.current?.contentWindow;
      if (!child || event.source !== child || event.origin !== "null") return;
      const message = event.data;
      if (!record(message) || message.jsonrpc !== "2.0" || !record(message.params)) return;
      if (message.method === "ui/resize") {
        const height = message.params.height;
        if (typeof height === "number" && Number.isFinite(height)) {
          setHeight(Math.max(100, Math.min(720, Math.round(height))));
        }
      }
      if (message.method === "ui/pinRework") {
        const draft = message.params.draft;
        if (typeof draft === "string" && draft.trim() && draft.length <= 2000) onDraftRework?.(draft.trim());
      }
    };
    window.addEventListener("message", receive);
    return () => window.removeEventListener("message", receive);
  }, [onDraftRework]);

  return <iframe ref={frame} title={title} sandbox="allow-scripts" referrerPolicy="no-referrer"
    style={{ display: "block", width: "100%", height, border: 0 }}
    srcDoc={`<!doctype html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="${sandboxPolicy}">${trustedBody}`} />;
}

function record(value: unknown): value is Record<string, unknown> {
  return Boolean(value && typeof value === "object" && !Array.isArray(value));
}
