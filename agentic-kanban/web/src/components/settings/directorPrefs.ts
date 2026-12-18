// The Director section of Settings, as native's director_prefs.rs: what the
// director may do on its own, the limits' ranges, and the pause-everything
// switch.
import type { DirectorAct, PauseState } from "@/api/client";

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

// pauseEverythingText is the pause-everything row's sentence for its state.
export function pauseEverythingText(st: PauseState | undefined): string {
  if (!st) return "Not connected to the server.";
  if (st.paused) {
    return "Paused. All directors are stopped; new workers and auto-review wait.";
  }
  return "Running. Pausing stops all directors and blocks new workers and auto-review.";
}

// pauseEverythingButton is the pause-everything row's button, or null when
// there's no connection.
export function pauseEverythingButton(
  st: PauseState | undefined,
): "Pause everything" | "Resume everything" | null {
  if (!st) return null;
  return st.paused ? "Resume everything" : "Pause everything";
}

// attachCommand attaches a shell to the board's director terminal.
export function attachCommand(boardId: number): string {
  return `kanban director attach --board ${boardId}`;
}
