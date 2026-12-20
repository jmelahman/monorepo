import { describe, expect, test } from "bun:test";
import { parseUnifiedDiff } from "@/unifiedDiff";

// Mirrors native's `parse_unified_diff` tests (native/linux/src/ticket_view.rs).
describe("parseUnifiedDiff", () => {
  test("counts files and classifies lines like native", () => {
    const patch = `diff --git a/scripts/oc_climb.py b/scripts/oc_climb.py
index 1111111..2222222 100644
--- a/scripts/oc_climb.py
+++ b/scripts/oc_climb.py
@@ -88,3 +88,5 @@ def rail_material(look):
     base = look.get("rail_steel", STEEL)
-    rough = 0.35
+    rough = 0.35 + 0.3 * look["rust"]
+    streaks = rain_streaks(scale=0.8)
+    base = darken(base)
     return Material(base, rough)
\\ No newline at end of file
diff --git a/old.txt b/new.txt
similarity index 100%
rename from old.txt
rename to new.txt
diff --git a/bin.png b/bin.png
Binary files a/bin.png and b/bin.png differ
`;
    const files = parseUnifiedDiff(patch);
    expect(files.map((f) => f.path)).toEqual([
      "scripts/oc_climb.py",
      "old.txt → new.txt",
      "bin.png",
    ]);
    expect(files[0].additions).toBe(3);
    expect(files[0].deletions).toBe(1);
    expect(files[0].lines.map((l) => l.kind)).toEqual([
      "hunk",
      "context",
      "del",
      "add",
      "add",
      "add",
      "context",
      "meta",
    ]);
    expect(files[1].additions).toBe(0);
    expect(files[1].lines).toEqual([]);
    expect(files[2].lines).toEqual([
      { n: 0, kind: "meta", text: "Binary files a/bin.png and b/bin.png differ" },
    ]);
  });

  test("a new file takes its path from +++, a deleted one keeps the header path", () => {
    const patch = [
      "diff --git a/docs/rail.md b/docs/rail.md",
      "new file mode 100644",
      "--- /dev/null",
      "+++ b/docs/rail.md",
      "@@ -0,0 +1 @@",
      "+# Rail",
      "diff --git a/gone.txt b/gone.txt",
      "deleted file mode 100644",
      "--- a/gone.txt",
      "+++ /dev/null",
      "@@ -1 +0,0 @@",
      "-bye",
    ].join("\r\n");
    const files = parseUnifiedDiff(patch);
    expect(files.map((f) => [f.path, f.additions, f.deletions])).toEqual([
      ["docs/rail.md", 1, 0],
      ["gone.txt", 0, 1],
    ]);
    expect(files[0].lines[1].text).toBe("+# Rail");
  });

  test("an empty patch has no files", () => {
    expect(parseUnifiedDiff("")).toEqual([]);
    expect(parseUnifiedDiff("\n")).toEqual([]);
  });
});
