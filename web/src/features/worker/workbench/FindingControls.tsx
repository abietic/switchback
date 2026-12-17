import { useEffect, useRef } from "react";
import { Crosshair, MessageSquareDiff } from "lucide-react";
import { findingLocation, type FindingTarget, type PatchReview } from "../PatchReview";
import type { FindingAnchor } from "./PatchReviewAdapter";

export interface FindingRework {
  allowed: (revision: number) => boolean;
  request: (target: FindingTarget) => void;
}

export type FindingFocus = { receipt: PatchReview; index: number; line: FindingAnchor };

type Props = { receipt: PatchReview; index: number; rework?: FindingRework };

function ReworkButton({ receipt, index, rework }: Props) {
  if (!rework?.allowed(receipt.revision)) return null;
  const finding = receipt.findings[index];
  return <button type="button" className="finding-action"
    aria-label={`针对 ${findingLocation(finding)} 返工`}
    onClick={() => rework.request({ revision: receipt.revision, reviewID: receipt.reviewID, finding })}>
    <MessageSquareDiff size={14} aria-hidden="true" />据此返工
  </button>;
}

export function FindingControls({ locate, ...props }: Props & { locate?: () => void }) {
  const finding = props.receipt.findings[props.index];
  if (!locate) return finding.side === "file" ? null :
    <small className="finding-unmapped">当前 Diff 中未能定位此行</small>;
  return <div className="finding-controls">
    <button type="button" className="finding-action" aria-label={`定位 ${findingLocation(finding)}`} onClick={locate}>
      <Crosshair size={14} aria-hidden="true" />定位到 Diff
    </button>
    <ReworkButton {...props} />
  </div>;
}

export function FindingNote({ focus, ...props }: Props & { focus?: FindingFocus }) {
  const finding = props.receipt.findings[props.index];
  const active = focus?.receipt === props.receipt && focus.index === props.index;
  const node = useRef<HTMLElement>(null);
  useEffect(() => {
    if (!active) return;
    const frame = requestAnimationFrame(() => {
      node.current?.focus({ preventScroll: true });
      node.current?.scrollIntoView({ block: "center", inline: "nearest" });
    });
    return () => cancelAnimationFrame(frame);
  }, [active, focus]);
  return <aside ref={node} className="finding-note" tabIndex={-1} data-active={active}
    aria-label={`Argus · ${findingLocation(finding)}`}>
    <div><strong>Argus · {finding.severity}</strong>
      <span>{finding.side === "old" ? "旧行" : "新行"} {finding.line}</span>
      <ReworkButton {...props} />
    </div>
    <p>{finding.summary}</p>
  </aside>;
}
