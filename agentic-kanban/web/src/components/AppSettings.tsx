import { useEffect, useRef, useState } from "react";
import { ACCENTS, type Accent, setAccent, useAccent } from "@/hooks/useAccent";
import { type Contrast, setContrast, useContrast } from "@/hooks/useContrast";
import { setThemeMode, type ThemeMode, useThemeMode } from "@/hooks/useThemeMode";
import { KeybindingsSettings } from "./KeybindingsSettings";
import { Modal } from "./Modal";
import { DirectorSettings } from "./settings/DirectorSettings";
import { TerminalSettings } from "./settings/TerminalSettings";
import { Tab } from "./Tab";

const ACCENT_LABELS: Record<Accent, string> = {
  red: "Red",
  orange: "Orange",
  amber: "Amber",
  green: "Green",
  teal: "Teal",
  blue: "Blue",
  indigo: "Indigo",
  purple: "Purple",
  pink: "Pink",
};

// The native client's Settings tabs, minus SERVER (native-only: the web app is
// served by the server it talks to). Every control applies as it changes.
type SettingsTab = "studio" | "terminal" | "appearance" | "shortcuts";

const TAB_LABELS: Record<SettingsTab, string> = {
  studio: "director",
  terminal: "terminal",
  appearance: "appearance",
  shortcuts: "shortcuts",
};

export function AppSettings({
  open,
  onClose,
  directorBoardId,
}: {
  open: boolean;
  onClose: () => void;
  directorBoardId?: number | null;
}) {
  const hasDirector = directorBoardId != null && directorBoardId > 0;
  const firstTab: SettingsTab = hasDirector ? "studio" : "terminal";
  const tabs: SettingsTab[] = hasDirector
    ? ["studio", "terminal", "appearance", "shortcuts"]
    : ["terminal", "appearance", "shortcuts"];

  const [tab, setTab] = useState<SettingsTab>(firstTab);
  const [briefOpen, setBriefOpen] = useState(false);
  const { mode } = useThemeMode();
  const contrast = useContrast();
  const accent = useAccent();

  // Each open starts on the first tab: Director when there is one.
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
        {tab === "terminal" && <TerminalSettings />}
        {tab === "appearance" && (
          <fieldset className="flex flex-col gap-2">
            <div className="flex flex-col gap-1">
              <span className="text-xs text-fg-muted">Theme</span>
              <ThemeModeToggle value={mode} onChange={setThemeMode} />
            </div>
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={contrast === "high"}
                onChange={(e) => setContrast(e.target.checked ? "high" : ("normal" as Contrast))}
              />
              <span>High contrast</span>
            </label>
            <div className="flex flex-col gap-1.5">
              <div className="flex items-baseline gap-2">
                <span className="text-xs text-fg-muted">Accent</span>
                <span className="font-mono text-xs text-fg-dim">{ACCENT_LABELS[accent]}</span>
              </div>
              <AccentSwatches value={accent} onChange={setAccent} />
            </div>
          </fieldset>
        )}
        {tab === "shortcuts" && <KeybindingsSettings />}
      </div>
    </Modal>
  );
}

function ThemeModeToggle({
  value,
  onChange,
}: {
  value: ThemeMode;
  onChange: (v: ThemeMode) => void;
}) {
  const opts: { v: ThemeMode; label: string }[] = [
    { v: "system", label: "System" },
    { v: "light", label: "Light" },
    { v: "dark", label: "Dark" },
  ];
  const activeIndex = Math.max(
    0,
    opts.findIndex((o) => o.v === value),
  );
  const refs = useRef<(HTMLButtonElement | null)[]>([]);
  const onKeyDown = (e: React.KeyboardEvent<HTMLButtonElement>) => {
    let next = activeIndex;
    if (e.key === "ArrowRight" || e.key === "ArrowDown") {
      next = (activeIndex + 1) % opts.length;
    } else if (e.key === "ArrowLeft" || e.key === "ArrowUp") {
      next = (activeIndex - 1 + opts.length) % opts.length;
    } else if (e.key === "Home") {
      next = 0;
    } else if (e.key === "End") {
      next = opts.length - 1;
    } else {
      return;
    }
    e.preventDefault();
    onChange(opts[next].v);
    refs.current[next]?.focus();
  };
  return (
    <div
      role="radiogroup"
      className="inline-flex w-fit overflow-hidden rounded border border-border"
    >
      {opts.map((o, i) => {
        const active = o.v === value;
        return (
          // custom-styled radio toggle; <input type="radio"> can't carry the same visual treatment.
          <button
            key={o.v}
            ref={(el) => {
              refs.current[i] = el;
            }}
            type="button"
            role="radio"
            aria-checked={active}
            tabIndex={active ? 0 : -1}
            onClick={() => onChange(o.v)}
            onKeyDown={onKeyDown}
            className={`px-3 py-1 text-sm transition-colors duration-150 ${
              i > 0 ? "border-l border-border" : ""
            } ${active ? "bg-accent-700 text-white" : "bg-surface text-fg hover:bg-surface-2"}`}
          >
            {o.label}
          </button>
        );
      })}
    </div>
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
