import type { ReactNode } from "react";
import type { QueueSummary } from "@/api/client";
import { formatBinding } from "@/keys/serialize";
import { getBinding } from "@/keys/storage";
import { QueueChip } from "./QueueChip";
import type { MainView } from "./shell";

export type TopView = "studio" | "progress" | "labs" | "board" | "overview";

export type ProjectOption = { id: string; label: string };

const TABS: { view: TopView; label: string }[] = [
  { view: "studio", label: "Studio" },
  { view: "progress", label: "Progress" },
  { view: "labs", label: "Labs" },
];

// TopBar is the Studio shell's header: the view tabs, the BOARD | TICKET
// switch, the project filter, the queue chip and Settings.
export function TopBar({
  view,
  onView,
  mainView,
  onMainView,
  projects,
  selectedProject,
  onSelectProject,
  queueBoardId,
  onQueueOpen,
  onOpenSettings,
  children,
}: {
  view: TopView;
  onView: (view: TopView) => void;
  mainView: MainView;
  onMainView: (view: MainView) => void;
  projects: ProjectOption[];
  selectedProject: string;
  onSelectProject: (project: string) => void;
  queueBoardId: number | null;
  onQueueOpen: (summary: QueueSummary | null) => void;
  onOpenSettings: () => void;
  // children sit after the project filter (the legacy board picker).
  children?: ReactNode;
}) {
  const inStudio = view === "studio";
  return (
    <header className="flex h-12 shrink-0 items-center gap-6 border-b border-border bg-bg px-5 font-mono text-[13px]">
      <nav aria-label="Views" className="flex h-full gap-6">
        {TABS.map((t) => (
          <ViewTab
            key={t.view}
            label={t.label}
            active={view === t.view}
            onClick={() => onView(t.view)}
          />
        ))}
      </nav>

      {inStudio && <MainViewSwitch value={mainView} onChange={onMainView} />}

      {view !== "board" && view !== "overview" && projects.length > 0 && (
        <select
          aria-label="Project"
          title="Project shown in every view"
          value={selectedProject}
          onChange={(e) => onSelectProject(e.target.value)}
          className="h-8 min-w-0 max-w-[22vw] cursor-pointer border border-border-strong bg-bg px-2 font-mono text-[13px] text-fg hover:border-accent-500 focus:border-accent-500 focus:outline-none"
        >
          <option value="all">All projects</option>
          {projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.label}
            </option>
          ))}
        </select>
      )}

      {children}

      <span className="ml-auto flex min-w-0 items-center gap-5">
        <QueueChip boardId={queueBoardId} onOpen={onQueueOpen} />
        <button
          type="button"
          onClick={onOpenSettings}
          className="shrink-0 font-mono text-[13px] text-fg-muted hover:text-accent-500"
        >
          Settings
        </button>
      </span>
    </header>
  );
}

function ViewTab({
  label,
  active,
  onClick,
}: {
  label: string;
  active: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-current={active || undefined}
      className={`flex shrink-0 items-center border-b-2 pt-0.5 font-mono text-[13px] uppercase tracking-[0.08em] transition-colors ${
        active
          ? "border-accent-500 text-accent-500"
          : "border-transparent text-fg-muted hover:text-fg"
      }`}
    >
      {label}
    </button>
  );
}

// MainViewSwitch is the BOARD | TICKET segmented control.
function MainViewSwitch({
  value,
  onChange,
}: {
  value: MainView;
  onChange: (view: MainView) => void;
}) {
  const key = getBinding("studio.mainView");
  const hint = key ? ` (${formatBinding(key)} toggles)` : "";
  const options: { view: MainView; label: string; title: string }[] = [
    { view: "board", label: "Board", title: `Board view${hint}` },
    { view: "ticket", label: "Ticket", title: `Sidebar and ticket view${hint}` },
  ];
  return (
    <fieldset aria-label="Main view" className="flex shrink-0 border border-border-strong">
      {options.map((o) => {
        const active = value === o.view;
        return (
          <button
            key={o.view}
            type="button"
            title={o.title}
            aria-pressed={active}
            onClick={() => onChange(o.view)}
            className={`px-3 py-1 font-mono text-[12px] uppercase tracking-[0.08em] ${
              active
                ? "bg-accent-600 text-primary-fg"
                : "text-fg-muted hover:bg-surface-2 hover:text-fg"
            }`}
          >
            {o.label}
          </button>
        );
      })}
    </fieldset>
  );
}
