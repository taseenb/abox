import { describe, expect, it } from "vitest";

import { parseDiff } from "./diff";

const TEXT = [
  "diff --git a/src/login.ts b/src/login.ts",
  "index 1111111..2222222 100644",
  "--- a/src/login.ts",
  "+++ b/src/login.ts",
  "@@ -1,3 +1,3 @@",
  " import { router } from './router';",
  "-redirect('/');",
  "+redirect(next);",
  "--- a line that was removed",
  "\\ No newline at end of file",
  "diff --git a/docs/new.md b/docs/new.md",
  "new file mode 100644",
  "--- /dev/null",
  "+++ b/docs/new.md",
  "@@ -0,0 +1 @@",
  "+# New",
  "diff --git a/old.txt b/old.txt",
  "deleted file mode 100644",
  "--- a/old.txt",
  "+++ /dev/null",
  "@@ -1 +0,0 @@",
  "-gone",
  "",
].join("\n");

describe("parseDiff", () => {
  it("cuts the text into its files, each named by its path after the change (before it, when deleted)", () => {
    const files = parseDiff(TEXT);
    expect(files.map((file) => [file.path, file.added, file.removed])).toEqual([
      ["src/login.ts", 1, 2],
      ["docs/new.md", 1, 0],
      ["old.txt", 0, 1],
    ]);
  });

  it("classes each line: the header's lines (+++ and --- among them) and a hunk's are not changes", () => {
    const [first] = parseDiff(TEXT);
    expect(first?.lines.map((line) => line.kind)).toEqual(["meta", "meta", "meta", "meta", "hunk", "context", "del", "add", "del", "meta"]);
  });

  it("takes the path from the header when no +++ or --- line names it (a binary file, a mode change)", () => {
    const files = parseDiff('diff --git a/img/logo.png b/img/logo.png\nBinary files a/img/logo.png and b/img/logo.png differ\ndiff --git "a/with space" "b/with space"\nold mode 100644\nnew mode 100755\n');
    expect(files.map((file) => file.path)).toEqual(["img/logo.png", "with space"]);
    expect(files[0]?.lines.map((line) => line.kind)).toEqual(["meta", "meta"]);
  });

  it("keeps text before the first header as its own section, and has nothing to show for an empty text", () => {
    expect(parseDiff("")).toEqual([]);
    expect(parseDiff("\n\n")).toEqual([]);
    const files = parseDiff("stray\ndiff --git a/x b/x\n");
    expect(files.map((file) => file.path)).toEqual(["", "x"]);
  });
});
