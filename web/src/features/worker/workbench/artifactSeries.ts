import type { ArtifactSummary } from "../../../api/contracts";

// A display label can change and is not unique. Only compare within one Task and report series.
export function seriesKey(artifact: ArtifactSummary) {
  return JSON.stringify([artifact.task_id, artifact.type, artifact.report_key]);
}

// Projection refreshes may reorder the array. Match the workbench's latest-artifact
// rule and retain server order for equal timestamps.
export function chronological(artifacts: ArtifactSummary[]) {
  const timestamp = (item: ArtifactSummary) => item.generated_at ? Date.parse(item.generated_at) || 0 : 0;
  return [...artifacts].sort((left, right) => timestamp(left) - timestamp(right));
}
