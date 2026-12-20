// Parses a unified diff (`git diff --no-color -M`) into per-file sections with
// addition/deletion counts and classified lines. A port of native's
// `parse_unified_diff` (native/linux/src/ticket_view.rs), so the web Diff tab
// shows the same files, counts and line colors as the native one.

export type DiffLineKind = "hunk" | "add" | "del" | "context" | "meta";

// `n` is the line's position within its file, a stable render key.
export type DiffLine = { n: number; kind: DiffLineKind; text: string };

export type DiffFile = {
  path: string;
  additions: number;
  deletions: number;
  lines: DiffLine[];
};

function stripDiffPrefix(raw: string): string {
  const trimmed = raw.trim().replace(/^"+|"+$/g, "");
  if (trimmed.startsWith("a/") || trimmed.startsWith("b/")) return trimmed.slice(2);
  return trimmed;
}

function gitHeaderPath(line: string): string {
  const rest = line.slice("diff --git ".length);
  // `a/<old> b/<new>`: split on the last ` b/` so most paths resolve cleanly.
  const i = rest.lastIndexOf(" b/");
  if (i >= 0) return rest.slice(i + 3).replace(/^"+|"+$/g, "");
  const parts = rest.split(/\s+/).filter(Boolean);
  return parts.length ? stripDiffPrefix(parts[parts.length - 1]) : line;
}

export function parseUnifiedDiff(patch: string): DiffFile[] {
  const files: DiffFile[] = [];
  let current: DiffFile | null = null;
  let inHunk = false;
  let renameFrom: string | null = null;
  const newFile = (path: string): DiffFile => ({ path, additions: 0, deletions: 0, lines: [] });
  const push = (file: DiffFile | null, kind: DiffLineKind, text: string) =>
    file?.lines.push({ n: file.lines.length, kind, text });

  // Like Rust's `str::lines`, a final newline doesn't start another line.
  const rawLines = patch.split("\n");
  if (patch.endsWith("\n")) rawLines.pop();
  for (const raw of rawLines) {
    const line = raw.endsWith("\r") ? raw.slice(0, -1) : raw;

    if (line.startsWith("diff --git ")) {
      if (current) files.push(current);
      current = newFile(gitHeaderPath(line));
      inHunk = false;
      renameFrom = null;
      continue;
    }
    if (line.startsWith("rename from ")) {
      renameFrom = line.slice("rename from ".length).trim();
      continue;
    }
    if (line.startsWith("rename to ")) {
      if (current) {
        const to = line.slice("rename to ".length).trim();
        current.path = renameFrom && renameFrom !== to ? `${renameFrom} → ${to}` : to;
        renameFrom = null;
      }
      continue;
    }
    if (line.startsWith("--- ")) {
      if (!current) current = newFile(stripDiffPrefix(line.slice(4)));
      inHunk = false;
      continue;
    }
    if (line.startsWith("+++ ")) {
      const p = stripDiffPrefix(line.slice(4));
      if (current && p !== "/dev/null" && p !== "" && !current.path.includes("→")) {
        current.path = p;
      }
      inHunk = false;
      continue;
    }
    if (line.startsWith("@@ ")) {
      inHunk = true;
      push(current, "hunk", line);
      continue;
    }
    if (inHunk) {
      if (!current) continue;
      if (line.startsWith("+")) {
        current.additions++;
        push(current, "add", line);
      } else if (line.startsWith("-")) {
        current.deletions++;
        push(current, "del", line);
      } else if (line.startsWith("\\")) {
        push(current, "meta", line);
      } else {
        push(current, "context", line);
      }
      continue;
    }
    if (line.startsWith("Binary files ") || line === "GIT binary patch") {
      push(current, "meta", line);
    }
  }
  if (current) files.push(current);
  return files;
}
