// The changed-files tree: building the folder/file tree from the flat list of
// changed paths and rendering its sidebar rows. Split out of DiffPanel.tsx.
import { type FileDiffMetadata } from "@pierre/diffs";
import { useState } from "react";

// Per-file change-type marker. The app's token palette has no green/yellow/blue,
// so additions/renames use fixed hexes that read on both light and dark themes;
// deletions reuse the theme-aware `text-danger` token.
function changeMarker(type: FileDiffMetadata["type"]): { label: string; cls: string } {
  switch (type) {
    case "new":
      return { label: "A", cls: "text-[#3fb950]" };
    case "deleted":
      return { label: "D", cls: "text-danger" };
    case "rename-pure":
    case "rename-changed":
      return { label: "R", cls: "text-[#58a6ff]" };
    default:
      return { label: "M", cls: "text-[#d29922]" };
  }
}

function fileStats(f: FileDiffMetadata): { adds: number; dels: number } {
  let adds = 0;
  let dels = 0;
  for (const h of f.hunks) {
    adds += h.additionLines;
    dels += h.deletionLines;
  }
  return { adds, dels };
}

type Leaf = { kind: "file"; name: string; path: string; file: FileDiffMetadata };
type Dir = { kind: "dir"; name: string; path: string; children: TreeNode[] };
type TreeNode = Leaf | Dir;

// buildTree turns the flat list of changed file paths into a nested
// folder/file tree (split on "/"), with directories sorted before files.
export function buildTree(files: FileDiffMetadata[]): TreeNode[] {
  const root: Dir = { kind: "dir", name: "", path: "", children: [] };
  for (const file of files) {
    const parts = file.name.split("/");
    let cur = root;
    parts.forEach((part, i) => {
      if (i === parts.length - 1) {
        cur.children.push({ kind: "file", name: part, path: file.name, file });
        return;
      }
      let next = cur.children.find((c): c is Dir => c.kind === "dir" && c.name === part);
      if (!next) {
        next = { kind: "dir", name: part, path: parts.slice(0, i + 1).join("/"), children: [] };
        cur.children.push(next);
      }
      cur = next;
    });
  }
  const sort = (nodes: TreeNode[]) => {
    nodes.sort((a, b) => {
      if (a.kind !== b.kind) return a.kind === "dir" ? -1 : 1;
      return a.name.localeCompare(b.name);
    });
    for (const n of nodes) if (n.kind === "dir") sort(n.children);
  };
  sort(root.children);
  return root.children;
}

// flattenLeaves walks the sorted tree depth-first so the stacked diffs render
// in the same order the sidebar lists them.
export function flattenLeaves(nodes: TreeNode[], out: FileDiffMetadata[] = []): FileDiffMetadata[] {
  for (const n of nodes) {
    if (n.kind === "file") out.push(n.file);
    else flattenLeaves(n.children, out);
  }
  return out;
}

export function TreeRows({
  nodes,
  depth,
  selected,
  viewedPaths,
  onSelect,
}: {
  nodes: TreeNode[];
  depth: number;
  selected: string | null;
  viewedPaths: ReadonlySet<string>;
  onSelect: (path: string) => void;
}) {
  return (
    <>
      {nodes.map((n) =>
        n.kind === "dir" ? (
          <DirRow
            key={n.path}
            dir={n}
            depth={depth}
            selected={selected}
            viewedPaths={viewedPaths}
            onSelect={onSelect}
          />
        ) : (
          <FileRow
            key={n.path}
            leaf={n}
            depth={depth}
            selected={selected}
            viewed={viewedPaths.has(n.path)}
            onSelect={onSelect}
          />
        ),
      )}
    </>
  );
}

function DirRow({
  dir,
  depth,
  selected,
  viewedPaths,
  onSelect,
}: {
  dir: Dir;
  depth: number;
  selected: string | null;
  viewedPaths: ReadonlySet<string>;
  onSelect: (path: string) => void;
}) {
  const [open, setOpen] = useState(true);
  return (
    <div>
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        style={{ paddingLeft: depth * 12 + 8 }}
        className="flex w-full items-center gap-1 py-1 pr-2 text-left text-fg-muted hover:bg-surface-2"
        title={dir.path}
      >
        <span aria-hidden className="w-3 shrink-0 text-center text-[10px]">
          {open ? "▾" : "▸"}
        </span>
        <span className="min-w-0 flex-1 truncate">{dir.name}</span>
      </button>
      {open && (
        <TreeRows
          nodes={dir.children}
          depth={depth + 1}
          selected={selected}
          viewedPaths={viewedPaths}
          onSelect={onSelect}
        />
      )}
    </div>
  );
}

function FileRow({
  leaf,
  depth,
  selected,
  viewed,
  onSelect,
}: {
  leaf: Leaf;
  depth: number;
  selected: string | null;
  viewed: boolean;
  onSelect: (path: string) => void;
}) {
  const { adds, dels } = fileStats(leaf.file);
  const marker = changeMarker(leaf.file.type);
  const active = selected === leaf.path;
  return (
    <button
      type="button"
      onClick={() => onSelect(leaf.path)}
      title={leaf.file.prevName ? `${leaf.file.prevName} → ${leaf.path}` : leaf.path}
      style={{ paddingLeft: depth * 12 + 8 }}
      className={`flex w-full items-center gap-2 py-1 pr-2 text-left hover:bg-surface-2 ${
        active ? "bg-surface-2 font-medium" : ""
      }`}
    >
      <span className={`w-3 shrink-0 text-center text-[10px] font-bold ${marker.cls}`}>
        {marker.label}
      </span>
      <span className={`min-w-0 flex-1 truncate ${viewed ? "text-fg-muted line-through" : ""}`}>
        {leaf.name}
      </span>
      {viewed ? (
        <span aria-hidden title="Viewed" className="shrink-0 text-[10px] text-[#3fb950]">
          ✓
        </span>
      ) : (
        <>
          {adds > 0 && <span className="shrink-0 text-[10px] text-[#3fb950]">+{adds}</span>}
          {dels > 0 && <span className="shrink-0 text-[10px] text-danger">−{dels}</span>}
        </>
      )}
    </button>
  );
}
