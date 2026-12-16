import { fontStack, parseTerminalPrefs, type TerminalPrefs } from "@/terminalStyle";
import { makePreferenceHook } from "./makePreferenceHook";

const KEY = "kanban.terminal";

// TERMINAL_PREFS_EVENT fires after the terminal style changes; open
// terminals listen for it to redraw with the new font and colours.
export const TERMINAL_PREFS_EVENT = "kanban:terminal-prefs";

// applyUiFont points the UI chrome at the terminal font, as native does:
// index.css resolves --font-sans and --font-mono through --font-terminal.
function applyUiFont(prefs: TerminalPrefs) {
  document.documentElement.style.setProperty("--font-terminal", fontStack(prefs.fontFamily));
}

const { use, set } = makePreferenceHook<TerminalPrefs>({
  key: KEY,
  event: TERMINAL_PREFS_EVENT,
  parse: parseTerminalPrefs,
  serialize: (v) => JSON.stringify(v),
  apply: applyUiFont,
});

export const useTerminalPrefs = use;
export const setTerminalPrefs = set;

// readTerminalPrefs is the saved style, for code outside React.
export function readTerminalPrefs(): TerminalPrefs {
  try {
    return parseTerminalPrefs(localStorage.getItem(KEY));
  } catch {
    return parseTerminalPrefs(null);
  }
}

// installTerminalPrefs applies the saved UI font before the first render.
export function installTerminalPrefs() {
  applyUiFont(readTerminalPrefs());
}
