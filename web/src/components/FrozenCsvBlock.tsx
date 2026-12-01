import { parse } from "csv-parse/browser/esm/sync";
import { useMemo, type ComponentProps } from "react";
import type { ExtraProps } from "react-markdown";

function readTable(source: string) {
  if (source.length > 64 * 1024) return { error: "CSV 超出预览大小，显示原文。" };
  try {
    const records = parse(source, { bom: true, skip_empty_lines: true, record_delimiter: ["\r\n", "\n", "\r"] });
    if (!records.length) return { error: "CSV 没有表头，显示原文。" };
    if (records.length > 201 || records[0].length > 32) {
      return { error: "表格超过 200 行数据或 32 列，显示原文。" };
    }
    return { records };
  } catch {
    return { error: "CSV 格式无效，显示原文。" };
  }
}

function FrozenTable({ source }: { source: string }) {
  const result = useMemo(() => readTable(source), [source]);
  if (!result.records) return <div><p>{result.error}</p><pre><code>{source}</code></pre></div>;
  const [headers, ...rows] = result.records;
  return <figure className="frozen-csv">
    <figcaption><strong>冻结数据表</strong><span>{rows.length} 行 · {headers.length} 列</span></figcaption>
    <div className="frozen-csv-scroll" tabIndex={0} role="region" aria-label="表格内容">
      <table aria-label="冻结数据表">
        <thead><tr>{headers.map((header, index) => <th scope="col" key={index}>{header}</th>)}</tr></thead>
        <tbody>{rows.map((row, index) => <tr key={index}>
          {row.map((cell, column) => <td key={column}>{cell}</td>)}
        </tr>)}</tbody>
      </table>
    </div>
    <details><summary>查看 CSV 原文</summary><pre><code>{source}</code></pre></details>
  </figure>;
}

export function FrozenCsvBlock({ node, children }: ComponentProps<"pre"> & ExtraProps) {
  const code = node?.children[0];
  if (code?.type === "element" && code.tagName === "code" && Array.isArray(code.properties.className)
    && code.properties.className.includes("language-csv")) {
    const text = code.children[0];
    if (text?.type === "text") return <FrozenTable source={text.value} />;
  }
  return <pre>{children}</pre>;
}
