// Per-session remembered tab (e.g. "agent", "diff"). One key per session id,
// so these must be cleaned up when a session is dropped (archive/delete) or
// they accumulate forever — see clearSessionTab, called from the store's
// orphan-session reconciliation in fetchBoardStructure.
const SESSION_TAB_KEY_PREFIX = "sessionPane.tab.";

export function readSessionTab(sessionId: number): string | null {
  try {
    return localStorage.getItem(SESSION_TAB_KEY_PREFIX + sessionId);
  } catch {
    return null;
  }
}

export function writeSessionTab(sessionId: number, tab: string): void {
  try {
    localStorage.setItem(SESSION_TAB_KEY_PREFIX + sessionId, tab);
  } catch {
    // ignore quota / disabled storage
  }
}

export function clearSessionTab(sessionId: number): void {
  try {
    localStorage.removeItem(SESSION_TAB_KEY_PREFIX + sessionId);
  } catch {
    // ignore disabled storage
  }
}
