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

// Progress thumbnail size: a zoom step (see THUMB_ZOOM_STEPS in
// ProgressView), shared by the camera sidebar, grid and filmstrip.
const PROGRESS_ZOOM_KEY = "progress.thumbZoom";

export function readProgressZoom(): number | null {
  try {
    const raw = localStorage.getItem(PROGRESS_ZOOM_KEY);
    if (raw == null) return null;
    const n = Number(raw);
    return Number.isInteger(n) ? n : null;
  } catch {
    return null;
  }
}

export function writeProgressZoom(step: number): void {
  try {
    localStorage.setItem(PROGRESS_ZOOM_KEY, String(step));
  } catch {
    // ignore quota / disabled storage
  }
}
