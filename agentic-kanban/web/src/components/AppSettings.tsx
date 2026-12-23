import { useEffect, useState } from "react";
import { ACCENT_LABELS, ACCENTS, type Accent, setAccent, useAccent } from "@/hooks/useAccent";
import { Modal } from "./Modal";
import { DirectorSettings } from "./settings/DirectorSettings";
import { InsightsSettings } from "./settings/InsightsSettings";
import { ShortcutsSettings } from "./settings/ShortcutsSettings";
import { TerminalSettings } from "./settings/TerminalSettings";
import { WorkerSettings } from "./settings/WorkerSettings";
import { Tab } from "./Tab";

// The native client's Settings tabs, minus SERVER (native-only: the web app is
// served by the server it talks to). Every control applies as it changes.
export type SettingsTab =
  "studio" | "workers" | "insights" | "terminal" | "appearance" | "shortcuts";

const TAB_LABELS: Record<SettingsTab, string> = {
  studio: "director",
  workers: "workers",
  insights: "insights",
  terminal: "terminal",
  appearance: "appearance",
  shortcuts: "shortcuts",
};

export function AppSettings({
  open,
  onClose,
  directorBoardId,
  initialTab,
}: {
  open: boolean;
  onClose: () => void;
  directorBoardId?: number | null;
  /** The tab to open on instead of the first. */
  initialTab?: SettingsTab;
}) {
  const hasDirector = directorBoardId != null && directorBoardId > 0;
  const firstTab: SettingsTab = initialTab ?? (hasDirector ? "studio" : "terminal");
  const tabs: SettingsTab[] = hasDirector
    ? ["studio", "workers", "insights", "terminal", "appearance", "shortcuts"]
    : ["terminal", "workers", "insights", "appearance", "shortcuts"];

  const [tab, setTab] = useState<SettingsTab>(firstTab);
  const [briefOpen, setBriefOpen] = useState(false);
  const accent = useAccent();

  // Each open starts on the asked tab, or the first: Director when there is one.
  useEffect(() => {
    if (open) setTab(firstTab);
  }, [open, firstTab]);

  return (
    <Modal open={open} onClose={onClose} title="Settings" busy={briefOpen}>
      <div
        data-settings-tabs
        className="flex flex-nowrap gap-x-2.5 overflow-x-auto border-b border-border px-6 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
      >
        {tabs.map((t) => (
          <Tab
            key={t}
            active={tab === t}
            onClick={() => setTab(t)}
            label={TAB_LABELS[t]}
            className="text-[10.5px] tracking-[0.04em]"
          />
        ))}
      </div>
      <div className="flex min-h-[420px] flex-col gap-5 p-6 text-sm">
        {tab === "studio" && hasDirector && (
          <DirectorSettings boardId={directorBoardId} onBriefOpenChange={setBriefOpen} />
        )}
        {tab === "workers" && <WorkerSettings />}
        {tab === "insights" && <InsightsSettings />}
        {tab === "terminal" && <TerminalSettings />}
        {tab === "appearance" && (
          // Native's Appearance page: dark-only, so the accent is its one row.
          <div className="flex items-center gap-3" data-settings-section="appearance">
            <span className="flex-1 text-fg">Accent</span>
            <span className="font-mono text-xs text-fg-dim">{ACCENT_LABELS[accent]}</span>
            <AccentSwatches value={accent} onChange={setAccent} />
          </div>
        )}
        {tab === "shortcuts" && <ShortcutsSettings />}
      </div>
    </Modal>
  );
}

function AccentSwatches({ value, onChange }: { value: Accent; onChange: (v: Accent) => void }) {
  return (
    <div className="flex flex-wrap gap-2">
      {ACCENTS.map((a) => {
        const active = a === value;
        return (
          <button
            key={a}
            type="button"
            data-accent-swatch={a}
            aria-label={ACCENT_LABELS[a]}
            aria-pressed={active}
            title={ACCENT_LABELS[a]}
            onClick={() => onChange(a)}
            data-accent={a}
            className={`h-7 w-7 rounded-full border border-border transition-transform duration-150 hover:scale-110 ${
              active ? "ring-2 ring-fg ring-offset-2 ring-offset-surface" : ""
            }`}
            style={{ backgroundColor: "var(--color-accent-500)" }}
          />
        );
      })}
    </div>
  );
}
