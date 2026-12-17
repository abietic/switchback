import { PatchReviewDetails, readPatchReview, type FindingActions, type PatchReview } from "./PatchReview";
import { useEffect, useState, type ReactNode } from "react";
import { RefreshCw, ScanSearch, BadgeCheck, ShieldAlert, ShieldCheck } from "lucide-react";
import { requireArray, requireRecord, type ArtifactSummary } from "../../api/contracts";
import { isCanonicalIdentity, isPositiveSafeInteger } from "../../api/contractPrimitives";

type FrozenArtifact = Pick<ArtifactSummary, "artifact_id" | "task_id" | "worker_run_id" | "checksum"> & { type?: ArtifactSummary["type"] };

type ReviewProgress = "queued" | "running" | "retrying" | "failed" | "superseded";

const progressText: Record<ReviewProgress, string> = {
  queued: "Argus 审核已排队。",
  running: "Argus 正在审核这版报告。",
  retrying: "Argus 正在等待重试。",
  failed: "Argus 审核失败，未生成回执。",
  superseded: "这版交付已结束，Argus 未生成回执。",
};

const patchProgressText: Record<ReviewProgress, string> = {
  queued: "这版补丁已排队，等待 Argus 评审。",
  running: "Argus 正在评审这版补丁。",
  retrying: "Argus 将重试这版补丁的评审。",
  failed: "这版补丁评审失败，未生成回执。",
  superseded: "这版补丁的评审已结束，未生成回执。",
};

function isReviewProgress(state: unknown): state is ReviewProgress {
  return typeof state === "string" && Object.hasOwn(progressText, state);
}

interface Receipt {
  verdict: "passed" | "rework_required";
  findings: { code: string; summary: string }[];
}

function readReceipt(value: unknown, artifactId: string, runId: string, checksum: string): Receipt {
  const receipt = requireRecord(value, "Argus receipt");
  if (receipt.schema_version !== "gateway.delivery_review.v1" || receipt.reviewer !== "argus" ||
    receipt.artifact_id !== artifactId || receipt.worker_run_id !== runId ||
    typeof receipt.artifact_sha256 !== "string" || `sha256:${receipt.artifact_sha256}` !== checksum ||
    !isPositiveSafeInteger(receipt.expected_task_revision) || !isCanonicalIdentity(receipt.review_run_id) ||
    typeof receipt.review_result_sha256 !== "string" || !/^[a-f0-9]{64}$/.test(receipt.review_result_sha256) ||
    typeof receipt.recorded_at !== "string" || !Number.isFinite(Date.parse(receipt.recorded_at)) ||
    (receipt.verdict !== "passed" && receipt.verdict !== "rework_required")) {
    throw new Error("Invalid Argus receipt");
  }
  const findings = requireArray(receipt.findings, "Argus findings").map((item) => {
    const finding = requireRecord(item, "Argus finding");
    if (!isCanonicalIdentity(finding.code) || typeof finding.summary !== "string" || !finding.summary.trim()) {
      throw new Error("Invalid Argus finding");
    }
    return { code: finding.code, summary: finding.summary };
  });
  if (findings.length > 20 || (receipt.verdict === "passed") !== (findings.length === 0)) {
    throw new Error("Invalid Argus verdict");
  }
  return { verdict: receipt.verdict, findings };
}

function readProgress(value: unknown, artifactId: string, runId: string, checksum: string): ReviewProgress {
  const progress = requireRecord(value, "Argus job status");
  if (progress.artifact_id !== artifactId || progress.worker_run_id !== runId ||
    typeof progress.artifact_sha256 !== "string" || `sha256:${progress.artifact_sha256}` !== checksum ||
    !isReviewProgress(progress.state)) {
    throw new Error("Invalid Argus job status");
  }
  return progress.state;
}

type ReviewSlots = {
  actions?: FindingActions;
  children?: (review?: PatchReview) => ReactNode;
};

export function DeliveryReviewFeedback({ artifact, ...slots }: ReviewSlots & { artifact?: FrozenArtifact }) {
  if (!artifact?.task_id) return slots.children?.();
  const { task_id: taskId, artifact_id: artifactId, worker_run_id: runId, checksum } = artifact;
  const patch = artifact.type === "patch";
  return <FrozenReceipt {...slots} patch={patch} key={JSON.stringify([taskId, artifactId, runId, checksum, patch])}
    taskId={taskId} artifactId={artifactId} runId={runId} checksum={checksum} />;
}

function FrozenReceipt({ taskId, artifactId, runId, checksum, patch, actions, children }: ReviewSlots & {
  patch: boolean;
  taskId: string; artifactId: string; runId: string; checksum: string;
}) {
  const [attempt, setAttempt] = useState(0);
  const [review, setReview] = useState<Receipt | PatchReview | ReviewProgress | "loading" | "reconnecting" | "empty" | "error">("loading");
  useEffect(() => {
    const controller = new AbortController();
    let refresh: number | undefined;
    let failures = 0;
    async function read() {
      let transient = true;
      try {
        const response = await fetch(`/api/v1/tasks/${encodeURIComponent(taskId)}/artifacts/${encodeURIComponent(artifactId)}/${patch ? "patch-review" : "delivery-review"}`, {
          signal: controller.signal,
          cache: "no-store",
        });
        transient = response.status >= 500;
        if (response.status === 404) {
          const error = requireRecord(await response.json(), "Argus response");
          if (error.code !== "target_unavailable") throw new Error("Unexpected Argus response");
          if (controller.signal.aborted) return;
          const progress = error.review_status === undefined ? "empty" : readProgress(error.review_status, artifactId, runId, checksum);
          setReview(progress);
          if (progress === "queued" || progress === "running" || progress === "retrying") {
            failures = 0;
            refresh = window.setTimeout(read, 3000);
          }
          return;
        }
        if (!response.ok) throw new Error("Unable to read review");
        const data: unknown = await response.json();
        const receipt = patch ? readPatchReview(data, taskId, artifactId, runId, checksum) : readReceipt(data, artifactId, runId, checksum);
        if (!controller.signal.aborted) setReview(receipt);
      } catch {
        if (controller.signal.aborted) return;
        if (patch && transient && failures < 3) {
          setReview("reconnecting");
          refresh = window.setTimeout(read, 3000 * 2 ** failures);
          failures++;
          return;
        }
        setReview("error");
      }
    }
    void read();
    return () => {
      controller.abort();
      window.clearTimeout(refresh);
    };
  }, [attempt, taskId, artifactId, runId, checksum, patch]);

  const receipt = typeof review === "object" && "verdict" in review ? review : undefined;
  const observation = typeof review === "object" && "assessment" in review ? review : undefined;
  return <><section className="studio-review" data-verdict={typeof review === "string" ? review : receipt?.verdict ?? observation?.assessment} aria-label="Argus 审核">
    <header><div>
      {patch ? <ScanSearch size={18} /> : receipt?.verdict === "rework_required" || review === "failed" ? <ShieldAlert size={18} /> : receipt ? <BadgeCheck size={18} /> : <ShieldCheck size={18} />}
      <strong>{patch ? "Argus 代码评审" : "Argus 独立审核"}</strong>
    </div><button className="secondary-button" type="button" title="刷新审核状态" aria-label="Check Argus review" disabled={review === "loading"} onClick={() => {
      setReview("loading");
      setAttempt((value) => value + 1);
    }}><RefreshCw size={14} /></button></header>
    {review === "loading" ? <p role="status">{patch ? "读取评审中…" : "Checking Argus review…"}</p> : null}
    {review === "reconnecting" ? <p role="status">暂时无法连接，正在重试读取评审状态。</p> : null}
    {review === "empty" ? <p role="status">{patch ? "这版补丁暂无可读回执。" : "No Argus review recorded for this artifact."}</p> : null}
    {review === "error" ? <p role="alert">{patch ? "无法核验这版补丁的评审回执。" : "Unable to read the Argus review."}</p> : null}
    {isReviewProgress(review) ?
      <p role={review === "failed" ? "alert" : "status"}>{patch ? patchProgressText[review] : progressText[review]}</p> : null}
    {observation ? <PatchReviewDetails review={observation} actions={actions} /> : null}
    {receipt ? <>
      <p role="status">{receipt.verdict === "passed" ? "Argus review passed." : "Argus requested rework."}</p>
      {receipt.findings.length ? <ul>
        {receipt.findings.map((finding, index) => <li key={`${finding.code}:${index}`}><code>{finding.code}</code><span>{finding.summary}</span></li>)}
      </ul> : null}
    </> : null}
  </section>{children?.(observation)}</>;
}
