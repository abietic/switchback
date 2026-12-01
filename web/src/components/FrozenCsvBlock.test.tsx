import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { SafeMarkdown } from "./SafeMarkdown";

const fence = (text: string, language = "csv") => ["```" + language, text, "```"].join("\n");

describe("frozen CSV in report Markdown", () => {
  it("renders quoted rows as literal text, retaining precision, blank fields and leading zeroes", () => {
    const source = 'ID,Label,Value,Note\r\n001,"x, ""y""",0.00,\r\n002,"line one\r\nline two",=1+2,<img src=x>';
    const { container } = render(<SafeMarkdown frozenTables>{fence(source)}</SafeMarkdown>);
    const table = screen.getByRole("table", { name: "冻结数据表" });
    expect(within(table).getAllByRole("row")).toHaveLength(3);
    expect(within(table).getAllByRole("cell").map((cell) => cell.textContent))
      .toEqual(["001", 'x, "y"', "0.00", "", "002", expect.stringMatching(/line one\r?\nline two/), "=1+2", "<img src=x>"]);
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector("details code")?.textContent).toContain('""y""');
  });

  it.each(["a,b\n1", 'a,b\n"unterminated,2', "a\n" + "r\n".repeat(201),
    Array.from({ length: 33 }, () => "column").join(","), "a\n" + "x".repeat(65536)])(
    "keeps the source when tabular preview is unavailable", (source) => {
      const { container } = render(<SafeMarkdown frozenTables>{fence(source)}</SafeMarkdown>);
      expect(screen.queryByRole("table")).toBeNull();
      expect(container.querySelector("pre code")?.textContent).toContain(source.trimEnd());
    });

  it("leaves ordinary Markdown and non-CSV code blocks alone", () => {
    const view = render(<SafeMarkdown>{fence("a,b\n1,2")}</SafeMarkdown>);
    expect(screen.queryByRole("table")).toBeNull();
    view.rerender(<SafeMarkdown frozenTables>{fence("a,b\n1,2", "text")}</SafeMarkdown>);
    expect(screen.queryByRole("table")).toBeNull();
    expect(view.container.querySelector("pre code")).toHaveTextContent("1,2");
  });
});
