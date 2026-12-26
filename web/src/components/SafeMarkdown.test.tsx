import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ReportMarkdown, SafeMarkdown } from "./SafeMarkdown";

describe("SafeMarkdown", () => {
  it("supports GFM while disabling raw HTML and automatic remote images", () => {
    const { container } = render(<SafeMarkdown>{`
| Result | Status |
| --- | --- |
| test | pass |

<script>window.stolen = true</script>

![remote diagram](https://example.com/tracker.png)
`}</SafeMarkdown>);
    expect(screen.getByRole("table")).toHaveTextContent("testpass");
    expect(screen.getByText("Image blocked: remote diagram")).toBeInTheDocument();
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
    expect(container).not.toHaveTextContent("window.stolen");
  });
});

describe("ReportMarkdown", () => {
  const appendix = "## Verification Appendix\n- Command withheld (completed, exit code 0) · `5d7963c4f471e142`\n";

  it.each([
    "Running tests.```markdown\n# Report\n\nDone\n```",
    "```csv\nid,result\n1,ok",
    "<!-- unfinished note",
  ])("keeps generated evidence outside unfinished Markdown in %s", body => {
    const content = body + "\n\nNo files changed.\n\n" + appendix;
    const { container } = render(<ReportMarkdown>{content}</ReportMarkdown>);
    expect(screen.getByRole("heading", { level: 2, name: "Verification Appendix" })).toBeVisible();
    expect(screen.getByText("5d7963c4f471e142").closest("li")).toHaveTextContent("exit code 0");
    expect(container.querySelector("pre")?.textContent ?? "").not.toContain("Verification Appendix");
  });

  it("does not promote a line of example text to a no-changes notice", () => {
    const content = "~~~text\nSample\n\nNo files changed.\n\n" + appendix;
    const { container } = render(<ReportMarkdown>{content}</ReportMarkdown>);
    expect(container.querySelector("pre")).toHaveTextContent("Sample No files changed.");
    expect(container.querySelector("p")).toBeNull();
    expect(screen.getByRole("heading", { level: 2 })).toHaveTextContent("Verification Appendix");
  });

  it("recognizes a frozen appendix with a multiline legacy command", () => {
    const legacy = "## Verification Appendix\n- Test: `rc=0\ngo test ./...` (completed)\n- ACP read (completed)\n";
    render(<ReportMarkdown>{"```\nexample\n\n" + legacy}</ReportMarkdown>);
    expect(screen.getByRole("heading", { level: 2 })).toHaveTextContent("Verification Appendix");
    expect(screen.getAllByRole("listitem")).toHaveLength(2);
  });

  it("keeps all commands when a report changes files and has no notice", () => {
    const content = "~~~\nlog\n\n" + appendix + "- `go test` (failed, exit code 3)\n";
    render(<ReportMarkdown>{content}</ReportMarkdown>);
    expect(screen.getAllByRole("listitem")).toHaveLength(2);
    expect(screen.getByText("go test").closest("li")).toHaveTextContent("exit code 3");
    expect(screen.queryByText("No files changed.")).toBeNull();
  });

  it("keeps examples intact and only separates the last generated list", () => {
    const example = "```md\nA sample\n\n" + appendix + "```";
    const { container, rerender } = render(<ReportMarkdown>{example + "\n\n" + appendix}</ReportMarkdown>);
    expect(screen.getAllByRole("heading", { level: 2 })).toHaveLength(1);
    expect(container.querySelector("pre")).toHaveTextContent("Verification Appendix");
    rerender(<ReportMarkdown>{example}</ReportMarkdown>);
    expect(screen.queryByRole("heading", { level: 2 })).toBeNull();
    rerender(<SafeMarkdown>{"```md\nA sample\n\n" + appendix}</SafeMarkdown>);
    expect(screen.queryByRole("heading", { level: 2 })).toBeNull();
  });
});
