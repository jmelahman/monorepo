// The Director section of Settings, as native's director_prefs.rs: what the
// director may do on its own, the limits' ranges, and the pause row.
import type { DirectorAct, DirectorStatus } from "@/api/client";

// DIRECTOR_PERMISSIONS are the "The director may" checkboxes, in the order
// the server keeps director.forbid. Operator mode is the fourth checkbox,
// not a forbid value.
export const DIRECTOR_PERMISSIONS: readonly { act: DirectorAct; label: string }[] = [
  { act: "workers", label: "Start and stop workers" },
  { act: "jobs", label: "Submit jobs" },
  { act: "land", label: "Land finished tickets" },
];

export const WORKERS_MAX = 8;
export const JOBS_MAX = 30;

// mayAct reports whether the director may do act on its own.
export function mayAct(forbid: readonly string[] | undefined, act: DirectorAct): boolean {
  return !(forbid ?? []).includes(act);
}

// withPermission is the forbid list after the user allows or forbids act,
// in DIRECTOR_PERMISSIONS order and without repeats.
export function withPermission(
  forbid: readonly string[] | undefined,
  act: DirectorAct,
  allowed: boolean,
): DirectorAct[] {
  return DIRECTOR_PERMISSIONS.map((p) => p.act).filter((a) =>
    a === act ? !allowed : !mayAct(forbid, a),
  );
}

// pauseText is the pause row's sentence for the director's state.
export function pauseText(st: DirectorStatus | undefined): string {
  if (!st) return "Not connected to a board.";
  if (st.running) return "Running. Pausing stops new work; workers finish theirs.";
  if (st.paused) return "Paused. Workers that were running finish their work.";
  if (st.enabled) return "Exited on its own. Start it again to carry on.";
  return "Off. Start it to run the board from its terminal.";
}

// pauseButton is the pause row's button, or null when there's no director.
export function pauseButton(st: DirectorStatus | undefined): "Pause" | "Resume" | "Start" | null {
  if (!st) return null;
  if (st.running) return "Pause";
  if (st.paused) return "Resume";
  return "Start";
}

// attachCommand attaches a shell to the board's director terminal.
export function attachCommand(boardId: number): string {
  return `kanban director attach --board ${boardId}`;
}
