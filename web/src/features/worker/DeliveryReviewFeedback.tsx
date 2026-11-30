import { useEffect, useState } from "react";
import { BadgeCheck, ShieldAlert, ShieldCheck } from "lucide-react";

interface Receipt {
  reviewer: "argus";
  verdict: "passed" | "rework_required";
  findings: { code: string; summary: string }[];
}

interface CurrentReview {
  task_revision: number;
  review: Receipt | null;
}

export function DeliveryReviewFeedback({ taskId, taskRevision }: { taskId: string; taskRevision: number }) {
  const [attempt, setAttempt] = useState(0);
  const [receipt, setReceipt] = useState<Receipt | null>(null);
  const [message, setMessage] = useState("Checking Argus review…");

  useEffect(() => {
    const controller = new AbortController();
    void (async () => {
      try {
        const response = await fetch(`/api/v1/tasks/${encodeURIComponent(taskId)}/delivery-review`, {
          signal: controller.signal,
          cache: "no-store",
        });
        if (!response.ok) throw new Error("Unable to read review");
        const result = await response.json() as CurrentReview;
        if (controller.signal.aborted) return;
        if (result.task_revision !== taskRevision) {
          setMessage("The delivery changed. Refresh its review actions before accepting.");
          return;
        }
        if (result.review !== null && (result.review?.reviewer !== "argus" ||
          !["passed", "rework_required"].includes(result.review.verdict) ||
          !Array.isArray(result.review.findings) ||
          result.review.findings.some((finding) => typeof finding?.code !== "string" || typeof finding.summary !== "string"))) {
          throw new Error("Invalid review receipt");
        }
        setReceipt(result.review);
        setMessage(result.review ? "" : "No Argus review recorded for this report.");
      } catch {
        if (!controller.signal.aborted) setMessage("Unable to read the Argus review.");
      }
    })();
    return () => controller.abort();
  }, [attempt, taskId, taskRevision]);

  return <section className="studio-review" data-verdict={receipt?.verdict ?? "pending"} aria-label="Argus 审核">
    <header><div>
      {receipt?.verdict === "rework_required" ? <ShieldAlert size={18} /> : receipt ? <BadgeCheck size={18} /> : <ShieldCheck size={18} />}
      <strong>Argus 独立审核</strong>
    </div><button className="secondary-button" type="button" aria-label="Check Argus review" onClick={() => {
      setReceipt(null);
      setMessage("Checking Argus review…");
      setAttempt((value) => value + 1);
    }}>重新校验</button></header>
    {message ? <p role="status">{message}</p> : null}
    {receipt ? <>
      <p role="status">{receipt.verdict === "passed" ? "Argus review passed." : "Argus requested rework."}</p>
      {receipt.findings.length ? <ul>
        {receipt.findings.map((finding, index) => <li key={`${finding.code}:${index}`}><code>{finding.code}</code><span>{finding.summary}</span></li>)}
      </ul> : null}
    </> : null}
  </section>;
}
