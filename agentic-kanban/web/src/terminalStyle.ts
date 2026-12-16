// Terminal style: the font and colours every terminal (agent, shell,
// director) draws with, and the font the UI chrome follows, as native's
// Settings → Terminal does (native/linux/src/term_theme.rs, theme.rs). The
// web has no Ghostty/kitty config to read, so it layers the user's overrides
// over the Studio defaults.

// TerminalPrefs is what the user set; anything unset takes the Studio default.
export type TerminalPrefs = {
  // fontFamily is a CSS family list, such as "JetBrains Mono, monospace".
  fontFamily?: string;
  // fontSize is in CSS pixels.
  fontSize?: number;
  // foreground is the text colour, "#rrggbb".
  foreground?: string;
  // background is the terminal's own background, "#rrggbb"; it is drawn only
  // while useBackground is on, otherwise terminals keep the Studio background.
  background?: string;
  useBackground: boolean;
};

export const DEFAULT_TERMINAL_PREFS: TerminalPrefs = { useBackground: false };

// Studio's terminal font: IBM Plex Mono 13px, falling back to DejaVu Sans Mono.
export const BUILTIN_FONT_FAMILY = "IBM Plex Mono, DejaVu Sans Mono";
export const BUILTIN_FONT_SIZE = 13;
export const FONT_SIZE_MIN = 6;
export const FONT_SIZE_MAX = 48;

const FALLBACK_FONTS = ["IBM Plex Mono", "DejaVu Sans Mono"];

// isHexColor accepts "#rgb" or "#rrggbb", the forms <input type="color"> and
// ghostty's theme parser both understand.
export function isHexColor(v: unknown): v is string {
  return typeof v === "string" && /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(v);
}

// parseTerminalPrefs reads the stored JSON, dropping anything malformed.
// It never throws.
export function parseTerminalPrefs(raw: string | null): TerminalPrefs {
  if (!raw) return { ...DEFAULT_TERMINAL_PREFS };
  let obj: unknown;
  try {
    obj = JSON.parse(raw);
  } catch {
    return { ...DEFAULT_TERMINAL_PREFS };
  }
  if (!obj || typeof obj !== "object") return { ...DEFAULT_TERMINAL_PREFS };
  const o = obj as Record<string, unknown>;
  const prefs: TerminalPrefs = { useBackground: o.useBackground === true };
  if (typeof o.fontFamily === "string" && o.fontFamily.trim()) {
    prefs.fontFamily = o.fontFamily.trim();
  }
  if (typeof o.fontSize === "number" && Number.isFinite(o.fontSize)) {
    prefs.fontSize = clampFontSize(o.fontSize);
  }
  if (isHexColor(o.foreground)) prefs.foreground = o.foreground;
  if (isHexColor(o.background)) prefs.background = o.background;
  return prefs;
}

export function clampFontSize(px: number): number {
  return Math.min(FONT_SIZE_MAX, Math.max(FONT_SIZE_MIN, Math.round(px * 2) / 2));
}

// fontStack turns a family list into a CSS font-family value with the Studio
// monospace fallbacks behind it, the way native's ui_font_css does: names
// are unquoted, deduplicated case-insensitively, re-quoted, and a generic
// "monospace" ends the list.
export function fontStack(fontFamily: string | undefined): string {
  const families: string[] = [];
  const add = (name: string) => {
    if (!families.some((f) => f.toLowerCase() === name.toLowerCase())) families.push(name);
  };
  for (const raw of (fontFamily ?? "").split(",")) {
    const name = raw
      .trim()
      .replace(/^["']+|["']+$/g, "")
      .trim();
    if (!name || name.toLowerCase() === "monospace") continue;
    add(name);
  }
  for (const f of FALLBACK_FONTS) add(f);
  return [
    ...families.map((f) => `"${f.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`),
    "monospace",
  ].join(", ");
}

export function terminalFontSize(prefs: TerminalPrefs): number {
  return prefs.fontSize ?? BUILTIN_FONT_SIZE;
}

// terminalColors layers the overrides over the theme's own colours, which
// the caller reads from the page (they change with light/dark mode).
export function terminalColors(
  prefs: TerminalPrefs,
  theme: { background: string; foreground: string },
): { background: string; foreground: string } {
  return {
    background: prefs.useBackground && prefs.background ? prefs.background : theme.background,
    foreground: prefs.foreground ?? theme.foreground,
  };
}
