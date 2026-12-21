import { useSyncExternalStore } from "react";

let nowSecs = Math.floor(Date.now() / 1000);
let timer: ReturnType<typeof setInterval> | null = null;
const listeners = new Set<() => void>();

function subscribe(cb: () => void): () => void {
  listeners.add(cb);
  if (timer == null) {
    nowSecs = Math.floor(Date.now() / 1000);
    timer = setInterval(() => {
      nowSecs = Math.floor(Date.now() / 1000);
      for (const l of listeners) l();
    }, 15_000);
  }
  return () => {
    listeners.delete(cb);
    if (listeners.size === 0 && timer != null) {
      clearInterval(timer);
      timer = null;
    }
  };
}

// Shared wall clock for duration labels. One 15s timer drives every subscriber;
// server data is still pushed by SSE, so this adds no API polling.
export function useNowSecs(): number {
  return useSyncExternalStore(
    subscribe,
    () => nowSecs,
    () => nowSecs,
  );
}
