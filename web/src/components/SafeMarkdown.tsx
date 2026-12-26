import type { ComponentProps } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { FrozenCsvBlock } from "./FrozenCsvBlock";

// renderReport appends a final list. Parse it independently so an unclosed
// fence or HTML block in the model's text cannot consume the evidence.
function reportParts(source: string) {
  const heading = "\n\n## Verification Appendix\n";
  const start = source.lastIndexOf(heading);
  if (start < 0) return [source];
  // Frozen legacy commands can span lines inside backticks. Leave preceding
  // text in its original context, including examples of "No files changed."
  const list = source.slice(start + heading.length);
  if (!/^(?:- (?:[^`\n]|`[^`]*`)+\n)+$/.test(list)) return [source];
  return [source.slice(0, start), source.slice(start)];
}

export function ReportMarkdown({ children }: { children: string }) {
  return <div className="report-markdown">
    {reportParts(children).map((part, index) => <MarkdownContent key={index} frozenTables>{part}</MarkdownContent>)}
  </div>;
}

export function SafeMarkdown({ children, className, frozenTables }: { children: string; className?: string; frozenTables?: boolean }) {
  return <div className={className}><MarkdownContent frozenTables={frozenTables}>{children}</MarkdownContent></div>;
}

function MarkdownContent({ children, frozenTables }: { children: string; frozenTables?: boolean }) {
  return <ReactMarkdown
    remarkPlugins={[remarkGfm]}
    skipHtml
    components={{
      ...(frozenTables && { pre: FrozenCsvBlock }),
      img: ({ alt }) => <span className="blocked-remote-image">Image blocked{alt ? `: ${alt}` : ""}</span>,
      a: (props: ComponentProps<"a">) => <a {...props} rel="noreferrer noopener" target="_blank" />,
    }}
  >{children}</ReactMarkdown>;
}
