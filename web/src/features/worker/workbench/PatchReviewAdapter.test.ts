import { describe, expect, it } from "vitest";
import { buildArtifactTreeInput, createArtifactTree } from "./ArtifactTreeAdapter";
import { findPatchLine, parsePatchReview } from "./PatchReviewAdapter";

const multiFilePatch = `diff --git a/src/a.ts b/src/a.ts
index 1111111..2222222 100644
--- a/src/a.ts
+++ b/src/a.ts
@@ -1 +1,2 @@
-const a = 1;
+const a = 2;
+export { a };
diff --git a/docs/new.md b/docs/new.md
new file mode 100644
--- /dev/null
+++ b/docs/new.md
@@ -0,0 +1 @@
+# New
`;

describe("PatchReviewAdapter", () => {
  it("characterizes the pinned Pierre parser behind Switchback-owned file statistics", () => {
    const review = parsePatchReview(multiFilePatch);
    expect(review.files.map((file) => [file.path, file.status])).toEqual([
      ["src/a.ts", "modified"],
      ["docs/new.md", "added"],
    ]);
    expect(review).toMatchObject({ additions: 3, deletions: 1, hunkCount: 2 });
    expect(review.files[0].diff.hunks).toHaveLength(1);
  });

  it("characterizes the pinned tree input and selection model", () => {
    const files = parsePatchReview(multiFilePatch).files;
    expect(buildArtifactTreeInput(files)).toEqual({
      paths: ["src/a.ts", "docs/new.md"],
      gitStatus: [
        { path: "src/a.ts", status: "modified" },
        { path: "docs/new.md", status: "added" },
      ],
    });
    const selected: string[] = [];
    const tree = createArtifactTree(files, "src/a.ts", (path) => selected.push(path));
    expect(tree.getSelectedPaths()).toEqual(["src/a.ts"]);
    tree.getItem("docs/new.md")?.select();
    expect(selected.at(-1)).toBe("docs/new.md");
    tree.cleanUp();
  });

  it("keeps empty and malformed patches explicit", () => {
    expect(parsePatchReview("")).toEqual({ files: [], additions: 0, deletions: 0, hunkCount: 0 });
    expect(() => parsePatchReview("not a diff")).toThrow();
  });
});

describe("finding anchors", () => {
  const renamed = parsePatchReview(`diff --git a/a/check.go b/b/check.go
similarity index 80%
rename from a/check.go
rename to b/check.go
--- a/a/check.go
+++ b/b/check.go
@@ -1 +1,2 @@
-f()
+g()
+g()
@@ -15,2 +16,1 @@
 keep()
-stale()
`);
  const finding = { path: "b/check.go", line: 2, side: "new" as const, severity: "high", summary: "Check." };

  it("distinguishes real a/ and b/ directories, renamed sides and separate hunks", () => {
    expect(findPatchLine(renamed, finding)).toEqual({ path: "b/check.go", hunk: 0, side: "additions", line: 2 });
    expect(findPatchLine(renamed, { ...finding, path: "a/check.go", line: 16, side: "old" }))
      .toEqual({ path: "b/check.go", hunk: 1, side: "deletions", line: 16 });
    expect(findPatchLine(renamed, { ...finding, path: "a/check.go", line: 1 })).toBeUndefined();
    expect(findPatchLine(renamed, { ...finding, path: "check.go" })).toBeUndefined();
  });

  it("rejects file-level, ambiguous and out-of-hunk coordinates", () => {
    expect(findPatchLine(renamed, { ...finding, side: "file" })).toBeUndefined();
    expect(findPatchLine(renamed, { ...finding, line: 3 })).toBeUndefined();
    expect(findPatchLine(renamed, { ...finding, line: 17 })).toBeUndefined();
    expect(findPatchLine({ ...renamed, files: [...renamed.files, ...renamed.files] }, finding)).toBeUndefined();
    const added = parsePatchReview(multiFilePatch);
    expect(findPatchLine(added, { ...finding, path: "docs/new.md", side: "old", line: 1 })).toBeUndefined();
  });
});
