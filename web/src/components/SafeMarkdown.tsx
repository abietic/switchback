import type { ComponentProps } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { FrozenCsvBlock } from "./FrozenCsvBlock";

export function SafeMarkdown({ children, className, frozenTables }: { children: string; className?: string; frozenTables?: boolean }) {
  return <div className={className}><ReactMarkdown
    remarkPlugins={[remarkGfm]}
    skipHtml
    components={{
      ...(frozenTables && { pre: FrozenCsvBlock }),
      img: ({ alt }) => <span className="blocked-remote-image">Image blocked{alt ? `: ${alt}` : ""}</span>,
      a: (props: ComponentProps<"a">) => <a {...props} rel="noreferrer noopener" target="_blank" />,
    }}
  >{children}</ReactMarkdown></div>;
}
