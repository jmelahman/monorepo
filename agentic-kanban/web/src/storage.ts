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
