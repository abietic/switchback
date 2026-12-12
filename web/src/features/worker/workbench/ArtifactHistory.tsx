import { FileCode2, FileText } from "lucide-react";
import type { ArtifactSummary } from "../../../api/contracts";
import { chronological, seriesKey } from "./artifactSeries";

export function ArtifactHistory({ artifacts, runID, selectedID, onOpen }: {
  artifacts: ArtifactSummary[];
  runID?: string;
  selectedID?: string;
  onOpen: (id: string) => void;
}) {
  // Number the full series before filtering. A round containing only V2 must keep its V2 label.
  const counts = new Map<string, number>();
  const records = chronological(artifacts).map((artifact) => {
    const key = seriesKey(artifact);
    const version = (counts.get(key) ?? 0) + 1;
    counts.set(key, version);
    return { artifact, version };
  }).filter(({ artifact }) => !runID || artifact.worker_run_id === runID);
  if (!records.length) return null;

  return <nav className="artifact-history" aria-label="产物记录">
    <h2>产物记录 <span>{records.length}</span></h2>
    {records.reverse().map(({ artifact, version }) => {
      const Icon = artifact.type === "patch" ? FileCode2 : FileText;
      const kind = artifact.type === "patch" ? "补丁" : "报告";
      const subtitle = [
        kind,
        artifact.task_id && "V" + version,
        artifact.completeness === "complete" ? artifact.size_bytes.toLocaleString() + " B" : artifact.completeness,
      ].filter(Boolean).join(" · ");
      return <button type="button" key={artifact.artifact_id} aria-current={selectedID === artifact.artifact_id}
        title={artifact.label} aria-label={artifact.label + " · " + subtitle}
        onClick={() => onOpen(artifact.artifact_id)}>
        <Icon size={16} aria-hidden="true" />
        <span><strong>{artifact.label}</strong><small>{subtitle}</small></span>
      </button>;
    })}
  </nav>;
}
