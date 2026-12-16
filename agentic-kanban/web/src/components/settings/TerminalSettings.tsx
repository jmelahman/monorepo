import { useState } from "react";
import { setTerminalPrefs, useTerminalPrefs } from "@/hooks/useTerminalPrefs";
import {
  BUILTIN_FONT_FAMILY,
  BUILTIN_FONT_SIZE,
  clampFontSize,
  FONT_SIZE_MAX,
  FONT_SIZE_MIN,
  type TerminalPrefs,
} from "@/terminalStyle";
import { Button } from "../Button";

// Studio's own terminal colours, shown in the pickers until the user picks.
const STUDIO_FOREGROUND = "#d4d4d8";
const STUDIO_BACKGROUND = "#000000";

// TerminalSettings is Settings → Terminal, native's terminal_prefs.rs for the
// web: the font and colours of every terminal, saved in this browser and
// applied live. The font family also sets the UI font, as on native. There is
// no "colors and font from" source: a browser can't read Ghostty or kitty's
// config.
export function TerminalSettings() {
  const prefs = useTerminalPrefs();
  const update = (change: Partial<TerminalPrefs>) => setTerminalPrefs({ ...prefs, ...change });

  // The family applies on Enter or when the field loses focus, so the UI
  // doesn't reflow on every keystroke.
  const [family, setFamily] = useState<string | null>(null);
  const commitFamily = () => {
    if (family == null) return;
    const f = family.trim();
    setFamily(null);
    if (f !== (prefs.fontFamily ?? "")) update({ fontFamily: f || undefined });
  };

  const fontSize = prefs.fontSize ?? BUILTIN_FONT_SIZE;
  const [size, setSize] = useState<string | null>(null);
  const commitSize = (raw: string) => {
    setSize(null);
    const n = Number(raw);
    if (!raw.trim() || !Number.isFinite(n)) return;
    const v = clampFontSize(n);
    if (v !== fontSize) update({ fontSize: v === BUILTIN_FONT_SIZE ? undefined : v });
  };

  return (
    <div className="flex flex-col gap-4" data-settings-section="terminal">
      <SettingRow title="Text color" htmlFor="terminal-fg">
        <span className="font-mono text-[12px] text-fg-muted">
          {prefs.foreground ? "Custom" : "From the theme"}
        </span>
        <input
          id="terminal-fg"
          type="color"
          aria-label="Text color"
          className="h-8 w-10 cursor-pointer border border-border-strong bg-surface p-0.5"
          value={prefs.foreground ?? STUDIO_FOREGROUND}
          onChange={(e) => update({ foreground: e.target.value })}
        />
        <Button
          type="button"
          variant="ghost"
          size="sm"
          title="Use the theme's text color"
          disabled={!prefs.foreground}
          onClick={() => update({ foreground: undefined })}
        >
          Reset
        </Button>
      </SettingRow>

      <SettingRow title="Font family" htmlFor="terminal-font-family">
        <input
          id="terminal-font-family"
          type="text"
          className="w-[16rem] max-w-full border border-border-strong bg-bg px-2.5 py-1.5 font-mono text-fg outline-none focus:border-accent-500"
          placeholder={BUILTIN_FONT_FAMILY}
          title="Applies to terminals and the UI (press Enter)"
          spellCheck={false}
          value={family ?? prefs.fontFamily ?? ""}
          onChange={(e) => setFamily(e.target.value)}
          onBlur={commitFamily}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              commitFamily();
            }
          }}
        />
      </SettingRow>
      <div className="-mt-2 text-[12px] text-fg-muted">
        Also the UI font. A font must be installed on this device; leave empty for the Studio font.
      </div>

      <SettingRow title="Font size" htmlFor="terminal-font-size">
        <input
          id="terminal-font-size"
          type="number"
          min={FONT_SIZE_MIN}
          max={FONT_SIZE_MAX}
          step={0.5}
          className="w-20 border border-border-strong bg-bg px-2.5 py-1.5 font-mono text-fg outline-none focus:border-accent-500"
          value={size ?? String(fontSize)}
          onChange={(e) => setSize(e.target.value)}
          onBlur={(e) => commitSize(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              commitSize(e.currentTarget.value);
            }
          }}
        />
        <Button
          type="button"
          size="icon"
          aria-label="Smaller font"
          disabled={fontSize <= FONT_SIZE_MIN}
          onClick={() => commitSize(String(fontSize - 1))}
        >
          −
        </Button>
        <Button
          type="button"
          size="icon"
          aria-label="Larger font"
          disabled={fontSize >= FONT_SIZE_MAX}
          onClick={() => commitSize(String(fontSize + 1))}
        >
          +
        </Button>
        <span className="font-mono text-[12px] text-fg-muted">px</span>
      </SettingRow>

      <SettingRow title="Use the terminal's background" htmlFor="terminal-use-bg">
        <input
          id="terminal-use-bg"
          type="checkbox"
          title="Off keeps the Studio black background"
          checked={prefs.useBackground}
          onChange={(e) => update({ useBackground: e.target.checked })}
        />
      </SettingRow>
      <SettingRow title="Background color" htmlFor="terminal-bg" dim={!prefs.useBackground}>
        <input
          id="terminal-bg"
          type="color"
          aria-label="Background color"
          className="h-8 w-10 cursor-pointer border border-border-strong bg-surface p-0.5 disabled:cursor-not-allowed"
          disabled={!prefs.useBackground}
          value={prefs.background ?? STUDIO_BACKGROUND}
          onChange={(e) => update({ background: e.target.value })}
        />
      </SettingRow>
    </div>
  );
}

function SettingRow({
  title,
  htmlFor,
  dim = false,
  children,
}: {
  title: string;
  htmlFor: string;
  dim?: boolean;
  children: React.ReactNode;
}) {
  return (
    <div className={`flex items-center gap-3 ${dim ? "opacity-50" : ""}`}>
      <label htmlFor={htmlFor} className="flex-1 text-fg">
        {title}
      </label>
      {children}
    </div>
  );
}
