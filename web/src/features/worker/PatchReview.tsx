import type { ReactNode } from "react";
import { requireArray, requireRecord } from "../../api/contracts";
import { isCanonicalIdentity, isNonNegativeSafeInteger, isPositiveSafeInteger } from "../../api/contractPrimitives";

const sha = (value: unknown): value is string => typeof value === "string" && /^[a-f0-9]{64}$/.test(value);
const reviewID = (value: unknown): value is string => typeof value === "string" && /^patch-[a-f0-9]{64}$/.test(value);

export function readPatchReview(value: unknown, task: string, artifact: string, run: string, checksum: string) {
  const r = requireRecord(value, "Patch review");
  if (r.schema_version !== "gateway.patch_review.v1" || r.reviewer !== "argus" || r.task_id !== task ||
    r.artifact_id !== artifact || r.worker_run_id !== run || !sha(r.artifact_sha256) || "sha256:" + r.artifact_sha256 !== checksum ||
    !isPositiveSafeInteger(r.task_revision) || !reviewID(r.review_id) || r.previous_review_id === r.review_id ||
    (r.previous_review_id !== "" && !reviewID(r.previous_review_id)) || !sha(r.policy_sha256) ||
    !sha(r.result_sha256) || !sha(r.source_sha256) || typeof r.base_commit !== "string" ||
    !/^[a-f0-9]{40}([a-f0-9]{24})?$/.test(r.base_commit) || (r.profile !== "patch-pi.v1" && r.profile !== "patch-static.v1")) {
    throw new Error("Mismatched patch review");
  }
  const dimensions = requireArray(r.dimensions, "Review dimensions");
  if (dimensions.length > 16 || !dimensions.every(isCanonicalIdentity) || (r.profile === "patch-pi.v1") !== (dimensions.length > 0)) {
    throw new Error("Invalid review dimensions");
  }
  const findings = requireArray(r.findings, "Patch findings").map((item) => {
    const f = requireRecord(item, "Patch finding");
    if (!isCanonicalIdentity(f.path) || !isCanonicalIdentity(f.severity) || !isNonNegativeSafeInteger(f.line) ||
      (f.side !== "file" && ((f.side !== "old" && f.side !== "new") || !f.line)) ||
      typeof f.summary !== "string" || !f.summary.trim()) throw new Error("Invalid patch finding");
    return { path: f.path, side: f.side, line: f.line, severity: f.severity, summary: f.summary };
  });
  if (findings.length > 256 || (r.coverage !== "partial" && r.coverage !== "complete")) throw new Error("Invalid coverage");
  const assessment = r.coverage === "partial" ? "inconclusive" : findings.length ? "findings" : "no_findings";
  if (r.assessment !== assessment) throw new Error("Invalid patch assessment");
  return {
    assessment, findings, dimensions, revision: r.task_revision, profile: r.profile, reviewID: r.review_id,
    previous: r.previous_review_id, policy: r.policy_sha256, digest: r.result_sha256,
    base: r.base_commit, source: r.source_sha256, patch: r.artifact_sha256, run,
  };
}

export type PatchReview = ReturnType<typeof readPatchReview>;

export type PatchFinding = PatchReview["findings"][number];
export type FindingTarget = { reviewID: string; revision: number; finding: PatchFinding };
export type FindingActions = (review: PatchReview, index: number) => ReactNode;

export function findingLocation(finding: PatchFinding) {
  return finding.side === "file" ? `${finding.path} · 文件` :
    `${finding.path}:${finding.line} · ${finding.side === "old" ? "旧行" : "新行"}`;
}

export function PatchReviewDetails({ review, actions }: { review: PatchReview; actions?: FindingActions }) {
  const partial = review.assessment === "inconclusive";
  const count = review.findings.length;
  const facts = [
    ["评审 ID", review.reviewID], ["前轮评审", review.previous], ["WorkerRun", review.run],
    ["基线提交", review.base], ["补丁摘要", review.patch], ["应用后源码", review.source],
    ["策略摘要", review.policy], ["回执摘要", review.digest],
  ];
  return <>
    <p role="status">{partial ? "部分覆盖，结论未定" : count ? "发现需核查的问题" : "评审范围内未发现问题"}</p>
    <div className="patch-observation">
      <div className="patch-review-meta">
        <span>交付 r{review.revision}</span>
        <span>{review.dimensions.length ? `${review.dimensions.length} 个评审维度` : "静态检查"}</span>
        <span>{count ? `${count} 条发现` : "0 条已确认问题"}</span>
      </div>
      {count > 0 ? <ul>{review.findings.map((finding, i) =>
        <li key={i}>
          <div><strong>{finding.severity}</strong>
            <code>{findingLocation(finding)}</code>
          </div>
          <span>{finding.summary}</span>
          {actions?.(review, i)}
        </li>)}</ul> : null}
      <details>
        <summary>{review.previous ? "复审回执" : "评审回执"} · {review.digest.slice(0, 12)}</summary>
        <div className="patch-scope">{[partial ? "部分覆盖" : "完整覆盖", review.profile, ...review.dimensions].join(" · ")}。评审结果仅供参考，验收由任务发起人决定。</div>
        <dl>{facts.filter(([, value]) => value).map(([label, value]) =>
          <div key={label}><dt>{label}</dt><dd><code>{value}</code></dd></div>)}</dl>
      </details>
    </div>
  </>;
}
