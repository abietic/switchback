import { parsePatchFiles, type FileDiffMetadata } from "@pierre/diffs";
import type { PatchFinding } from "../PatchReview";

export type PatchFileStatus = "modified" | "added" | "deleted" | "renamed";

export interface PatchReviewFile {
  id: string;
  path: string;
  previousPath?: string;
  status: PatchFileStatus;
  additions: number;
  deletions: number;
  hunkCount: number;
  diff: FileDiffMetadata;
}

export interface PatchReviewModel {
  files: PatchReviewFile[];
  additions: number;
  deletions: number;
  hunkCount: number;
}

export function parsePatchReview(content: string): PatchReviewModel {
  if (content.length === 0) return { files: [], additions: 0, deletions: 0, hunkCount: 0 };
  const files = parsePatchFiles(content, "switchback-workbench", true)
    .flatMap((patch) => patch.files)
    .map(toPatchReviewFile);
  if (files.length === 0) throw new Error("Patch contains no reviewable files");
  return {
    files,
    additions: files.reduce((total, file) => total + file.additions, 0),
    deletions: files.reduce((total, file) => total + file.deletions, 0),
    hunkCount: files.reduce((total, file) => total + file.hunkCount, 0),
  };
}

function toPatchReviewFile(diff: FileDiffMetadata): PatchReviewFile {
  // Pierre has already stripped Git's a/ and b/ prefixes. An actual top-level
  // directory named a or b is part of the review identity.
  const path = diff.name;
  return {
    id: `${statusFor(diff.type)}:${path}`,
    path,
    previousPath: diff.prevName,
    status: statusFor(diff.type),
    additions: diff.hunks.reduce((total, hunk) => total + hunk.additionLines, 0),
    deletions: diff.hunks.reduce((total, hunk) => total + hunk.deletionLines, 0),
    hunkCount: diff.hunks.length,
    diff,
  };
}

export type FindingAnchor = {
  path: string;
  hunk: number;
  side: "deletions" | "additions";
  line: number;
};

// Never infer a nearby line or match a basename. File-level observations
// have no line to highlight, even when a reviewer supplies a line hint.
export function findPatchLine(review: PatchReviewModel, finding: PatchFinding): FindingAnchor | undefined {
  if (finding.side === "file") return;
  const old = finding.side === "old";
  const files = review.files.filter((file) =>
    (old ? file.previousPath ?? file.path : file.path) === finding.path);
  if (files.length !== 1) return;
  const [file] = files;
  if (review.files.some((other) => other !== file && other.path === file.path)) return;
  let anchor: FindingAnchor | undefined;
  for (const [index, hunk] of file.diff.hunks.entries()) {
    const start = old ? hunk.deletionStart : hunk.additionStart;
    const count = old ? hunk.deletionCount : hunk.additionCount;
    if (finding.line < start || finding.line >= start + count) continue;
    if (anchor) return;
    anchor = { path: file.path, hunk: index, side: old ? "deletions" : "additions", line: finding.line };
  }
  return anchor;
}

function statusFor(type: FileDiffMetadata["type"]): PatchFileStatus {
  if (type === "new") return "added";
  if (type === "deleted") return "deleted";
  if (type === "rename-pure" || type === "rename-changed") return "renamed";
  return "modified";
}
