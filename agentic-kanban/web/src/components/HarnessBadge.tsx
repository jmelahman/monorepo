import type { ReactNode } from "react";

// Shared harness identity: one mapping from harness id to its color class and
// icon, used by the ticket assignee card badge and sidebar tags. The colors
// themselves live once in index.css as `.harness-*` classes.
const HARNESS_CLASSES: Record<string, string> = {
  claude: "harness-claude",
  "claude-code": "harness-claude",
  agy: "harness-agy",
  antigravity: "harness-agy",
  codex: "harness-codex",
  openai: "harness-codex",
  opencode: "harness-opencode",
};

export function harnessClass(id?: string | null): string | undefined {
  if (!id) return undefined;
  return HARNESS_CLASSES[id.trim().toLowerCase()];
}

const ICON_PROPS = {
  width: 12,
  height: 12,
  viewBox: "0 0 16 16",
  fill: "none",
  stroke: "currentColor",
  "aria-hidden": true,
  className: "shrink-0",
} as const;

function iconBody(id: string): ReactNode {
  switch (id.trim().toLowerCase()) {
    case "claude":
    case "claude-code":
      return (
        <>
          <g strokeWidth="1.55" strokeLinecap="round">
            <line x1="8.00" y1="7.00" x2="8.00" y2="1.80" />
            <line x1="8.59" y1="7.19" x2="11.12" y2="3.71" />
            <line x1="8.95" y1="7.69" x2="13.90" y2="6.08" />
            <line x1="8.95" y1="8.31" x2="13.04" y2="9.64" />
            <line x1="8.59" y1="8.81" x2="11.64" y2="13.02" />
            <line x1="8.00" y1="9.00" x2="8.00" y2="13.30" />
            <line x1="7.41" y1="8.81" x2="4.36" y2="13.02" />
            <line x1="7.05" y1="8.31" x2="2.96" y2="9.64" />
            <line x1="7.05" y1="7.69" x2="2.10" y2="6.08" />
            <line x1="7.41" y1="7.19" x2="4.88" y2="3.71" />
          </g>
          <circle cx="8" cy="8" r="1.3" fill="currentColor" />
        </>
      );
    case "agy":
    case "antigravity":
      return (
        <g strokeWidth="1.65" strokeLinecap="round" strokeLinejoin="round">
          <path d="M3.1 13.4 C3.7 9.4 5.2 4.7 8 2.6 C10.8 4.7 12.3 9.4 12.9 13.4" />
          <path d="M5.3 10.2 H10.7" />
        </g>
      );
    case "codex":
    case "openai":
      return (
        <g strokeWidth="1.65" strokeLinecap="round" strokeLinejoin="round">
          <path d="M6.2 4.2 L2.6 8 L6.2 11.8" />
          <path d="M9.8 4.2 L13.4 8 L9.8 11.8" />
        </g>
      );
    case "opencode":
      return (
        <g strokeWidth="2.2" strokeLinejoin="miter">
          <path d="M3.2 2.8 H12.8 V13.2 H3.2 Z" />
        </g>
      );
    default:
      return null;
  }
}

export function HarnessIcon({ harness, size = 12 }: { harness: string; size?: number }) {
  return (
    <svg {...ICON_PROPS} width={size} height={size}>
      {iconBody(harness)}
    </svg>
  );
}

// Wraps a harness's icon + label in the shared color class.
export function HarnessBadge({
  harness,
  size = 12,
  className,
  children,
}: {
  harness: string;
  size?: number;
  className?: string;
  children: ReactNode;
}) {
  const colorClass = harnessClass(harness);
  return (
    <span
      className={`inline-flex items-center gap-1 ${colorClass ?? ""} ${className ?? ""}`.trim()}
    >
      <HarnessIcon harness={harness} size={size} />
      {children}
    </span>
  );
}
