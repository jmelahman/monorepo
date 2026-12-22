import { useEffect, useRef } from "react";
import type { ITheme, Terminal as GhosttyTerminal } from "ghostty-web";
import { sessionPtyWsPath } from "@/api/client";
import { readTerminalPrefs, TERMINAL_PREFS_EVENT } from "@/hooks/useTerminalPrefs";
import { APPEARANCE_EVENT } from "@/hooks/useAccent";
import { fontStack, terminalColors, terminalFontSize } from "@/terminalStyle";
import { attachSoftKeyboardInput } from "@/terminalInput";

// ghostty-web is a ~600 KB WASM module. Both importing it (which pulls the WASM
// chunk) and init() (which compiles it) used to run at module-eval of this
// file — and this file sits in the eager App → TerminalsRoot import graph, so
// the terminal WASM downloaded and compiled on every page load, even for users
// who never open a terminal. Defer both to the first PtyTerminal mount via a
// memoized promise, so concurrent terminals share one module load + one init
// and the weight stays off the initial page load.
let ghosttyReady: Promise<typeof import("ghostty-web")> | null = null;
function loadGhostty(): Promise<typeof import("ghostty-web")> {
  if (!ghosttyReady) {
    ghosttyReady = import("ghostty-web").then(async (mod) => {
      await mod.init();
      return mod;
    });
  }
  return ghosttyReady;
}

// getTerminalTheme is the page theme's colours under the user's Settings →
// Terminal overrides.
function getTerminalTheme(): ITheme {
  const cs = getComputedStyle(document.documentElement);
  return terminalColors(readTerminalPrefs(), {
    background: cs.getPropertyValue("--color-bg").trim(),
    foreground: cs.getPropertyValue("--color-fg").trim(),
  });
}

type Props = {
  sessionId: number;
  kind: "agent" | "shell";
  mountTarget: HTMLElement | null;
  // wsPath overrides the session's socket, e.g. for a director's agent.
  wsPath?: string;
  // When true (the default for agent sockets), pass ?attach=existing so
  // opening a ticket joins a running agent without starting a new one.
  // See REGRESSIONS.md: "Opening a ticket starts its agent".
  attachExisting?: boolean;
  // focusRequested focuses the terminal as it mounts (the default). Pass false
  // for a terminal that should only take focus from a direct user action; set
  // it when that action happens.
  focusRequested?: boolean;
  // onFocusRequested runs once the terminal has actually taken the requested
  // focus, so the owner can clear its one-shot request.
  onFocusRequested?: () => void;
};

export function PtyTerminal({
  sessionId,
  kind,
  mountTarget,
  wsPath,
  attachExisting = true,
  focusRequested = true,
  onFocusRequested,
}: Props) {
  const wrapperRef = useRef<HTMLDivElement | null>(null);
  const hostRef = useRef<HTMLDivElement | null>(null);
  const fitRef = useRef<(() => void) | null>(null);
  const termRef = useRef<GhosttyTerminal | null>(null);
  const focusHostRef = useRef<((options?: FocusOptions) => void) | null>(null);
  const focusRequestedRef = useRef(focusRequested);
  const onFocusRequestedRef = useRef(onFocusRequested);
  useEffect(() => {
    focusRequestedRef.current = focusRequested;
    onFocusRequestedRef.current = onFocusRequested;
  }, [focusRequested, onFocusRequested]);

  useEffect(() => {
    let cancelled = false;
    let cleanup: (() => void) | null = null;

    const wrapper = document.createElement("div");
    wrapper.style.position = "relative";
    wrapper.style.height = "100%";
    wrapper.style.width = "100%";

    const host = document.createElement("div");
    host.dataset.terminal = "true";
    host.style.height = "100%";
    host.style.width = "100%";
    wrapper.appendChild(host);

    wrapperRef.current = wrapper;
    hostRef.current = host;
    getOffscreenContainer().appendChild(wrapper);

    loadGhostty().then(({ Terminal }) => {
      if (cancelled) return;

      const prefs = readTerminalPrefs();
      const term = new Terminal({
        fontFamily: fontStack(prefs.fontFamily),
        fontSize: terminalFontSize(prefs),
        theme: getTerminalTheme(),
      });
      termRef.current = term;
      // ghostty's open() focuses the host and schedules another focus on the
      // next tick. When this terminal isn't allowed to take focus yet, swallow
      // both calls so a field elsewhere keeps the keyboard.
      const nativeFocus = host.focus.bind(host);
      focusHostRef.current = nativeFocus;
      let suppressGhosttyFocus = !focusRequestedRef.current;
      if (suppressGhosttyFocus) {
        host.focus = (options?: FocusOptions) => {
          if (!suppressGhosttyFocus) nativeFocus(options);
        };
      }
      term.open(host);
      if (suppressGhosttyFocus) {
        window.setTimeout(() => {
          suppressGhosttyFocus = false;
        }, 0);
      }
      // open() makes the host editable; keep phone keyboards from capitalising
      // or "correcting" what is typed into it.
      host.setAttribute("autocapitalize", "off");
      host.setAttribute("autocorrect", "off");
      host.spellcheck = false;

      // Fit the terminal to fill the host box exactly. Two ghostty quirks
      // otherwise leave a visible margin on the right and bottom:
      //
      //  1. Its bundled FitAddon reserves a hard-coded 15px scrollbar gutter
      //     (we draw the scrollbar onto the canvas instead, so that strip is
      //     dead space). We skip the addon and floor to whole cells against
      //     the full host width/height ourselves to reclaim it.
      //  2. A character grid only lands on whole cells, so cols×cellWidth is
      //     still up to one cell short of the host. ghostty sizes the <canvas>
      //     to that grid (and writes it as an inline width/height), so we
      //     stretch the canvas back to 100% to cover the sub-cell remainder.
      //     That stretch is under one cell per axis — visually imperceptible,
      //     and small enough that cell-based click/selection mapping (which
      //     divides the canvas rect by the cell size) stays accurate.
      //
      // ghostty only rewrites the inline canvas size from term.resize() and
      // font changes; we own every resize via this function and refit after
      // every font change (applyFont below), so re-applying the stretch here
      // is sufficient.
      // See REGRESSIONS.md: "ghostty-web canvas doesn't fill its container".
      const fitToHost = () => {
        const m = term.renderer?.getMetrics();
        if (!m?.width || !m.height) return;
        const cols = Math.max(1, Math.floor(host.clientWidth / m.width));
        const rows = Math.max(1, Math.floor(host.clientHeight / m.height));
        const shrunk = rows < term.rows;
        if (cols !== term.cols || rows !== term.rows) term.resize(cols, rows);
        // Losing rows (the mobile soft keyboard opening) must leave the live
        // prompt in view, not strand the viewport up in scrollback.
        if (shrunk) term.scrollToBottom();
        const canvas = host.querySelector("canvas");
        if (canvas) {
          canvas.style.width = "100%";
          canvas.style.height = "100%";
        }
      };
      fitRef.current = fitToHost;
      fitToHost();
      // Bypass term.focus() — it calls host.focus() with no options, so the
      // browser scrolls the host into view. With the mobile soft keyboard
      // open the visual viewport is short, so that scroll lands the terminal
      // in the middle of the screen instead of pinned to the top of the pane.
      if (wrapper.parentElement !== getOffscreenContainer() && focusRequestedRef.current) {
        focusHostRef.current?.({ preventScroll: true });
        onFocusRequestedRef.current?.();
      }

      const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
      const resolvedPath =
        wsPath ??
        (kind === "shell"
          ? `/ws/sessions/${sessionId}/shell`
          : sessionPtyWsPath(sessionId, { attachExisting }));
      const wsUrl = `${proto}//${window.location.host}${resolvedPath}`;
      const ws = new WebSocket(wsUrl);
      ws.binaryType = "arraybuffer";

      const controls = createTerminalControls(term, () => {
        if (ws.readyState === WebSocket.OPEN) ws.send("\x0c");
      });
      wrapper.appendChild(controls.element);

      const sendResize = () => {
        ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
      };

      ws.onopen = () => {
        sendResize();
      };
      ws.onmessage = (e) => {
        if (typeof e.data === "string") {
          term.write(e.data);
        } else {
          term.write(new Uint8Array(e.data));
        }
      };
      ws.onclose = () => {
        term.write("\r\n[disconnected]\r\n");
      };

      const sendInput = (data: string) => {
        if (ws.readyState === WebSocket.OPEN) ws.send(data);
      };
      const dataDisp = term.onData(sendInput);
      // ghostty only types from keydown, which phone keyboards don't use.
      // See REGRESSIONS.md: "Soft keyboards don't type through keydown".
      const detachSoftKeyboard = attachSoftKeyboardInput(host, sendInput);
      const resizeDisp = term.onResize(() => {
        if (ws.readyState === WebSocket.OPEN) sendResize();
      });

      let fitTimer: number | null = null;
      const scheduleFit = () => {
        if (fitTimer != null) clearTimeout(fitTimer);
        fitTimer = window.setTimeout(() => {
          fitTimer = null;
          fitToHost();
        }, 80);
      };
      const observer = new ResizeObserver(scheduleFit);
      observer.observe(host);

      const onAppearance = () => {
        term.options.theme = getTerminalTheme();
      };
      window.addEventListener(APPEARANCE_EVENT, onAppearance);

      // Settings → Terminal changes apply live. A font change resizes the
      // canvas to the new cell grid, so refit to the host straight after.
      let disposed = false;
      const applyFont = () => {
        if (disposed) return;
        const p = readTerminalPrefs();
        term.options.fontFamily = fontStack(p.fontFamily);
        term.options.fontSize = terminalFontSize(p);
        fitToHost();
      };
      const onTerminalPrefs = () => {
        applyFont();
        onAppearance();
      };
      window.addEventListener(TERMINAL_PREFS_EVENT, onTerminalPrefs);
      // A web font that finishes loading after open() leaves the cells sized
      // for its fallback; measure again once fonts are in. ghostty ignores a
      // same-value option set, so nudge the size to force a re-measure.
      if (document.fonts?.status === "loading") {
        void document.fonts.ready.then(() => {
          if (disposed) return;
          term.options.fontSize = terminalFontSize(readTerminalPrefs()) + 0.5;
          applyFont();
        });
      }

      cleanup = () => {
        disposed = true;
        if (fitTimer != null) clearTimeout(fitTimer);
        observer.disconnect();
        window.removeEventListener(APPEARANCE_EVENT, onAppearance);
        window.removeEventListener(TERMINAL_PREFS_EVENT, onTerminalPrefs);
        dataDisp.dispose();
        detachSoftKeyboard();
        resizeDisp.dispose();
        // Drop handlers before close() — the close event fires async and
        // would otherwise call term.write() on the disposed terminal.
        ws.onopen = null;
        ws.onmessage = null;
        ws.onclose = null;
        ws.close();
        // Workaround for coder/ghostty-web#141: ghostty_terminal_free
        // corrupts the shared WASM heap if the terminal processed a
        // multi-codepoint grapheme cluster, breaking every later terminal on
        // the page. Null wasmTerm so dispose() skips that call. Remove once
        // the fix in coder/ghostty-web#142 ships.
        // See REGRESSIONS.md: "ghostty-web terminal dispose poisons the WASM heap".
        (term as unknown as { wasmTerm?: unknown }).wasmTerm = undefined;
        term.dispose();
        controls.dispose();
      };
    });

    return () => {
      cancelled = true;
      cleanup?.();
      wrapper.remove();
      wrapperRef.current = null;
      hostRef.current = null;
      fitRef.current = null;
      termRef.current = null;
      focusHostRef.current = null;
    };
  }, [sessionId, kind, wsPath, attachExisting]);

  useEffect(() => {
    const wrapper = wrapperRef.current;
    if (!wrapper) return;
    const target = mountTarget ?? getOffscreenContainer();
    if (wrapper.parentElement === target) return;
    target.appendChild(wrapper);
    fitRef.current?.();
    if (mountTarget && focusRequestedRef.current && focusHostRef.current) {
      focusHostRef.current({ preventScroll: true });
      onFocusRequestedRef.current?.();
    }
  }, [mountTarget]);

  // A one-shot focus request can arrive after the terminal is already mounted
  // (for example its shortcut while it is already showing) or before ghostty
  // finishes loading; the latter waits for loadGhostty to consume it.
  // See REGRESSIONS.md: "Director terminal takes focus only for a direct action".
  useEffect(() => {
    if (!focusRequested) return;
    const wrapper = wrapperRef.current;
    const host = focusHostRef.current;
    if (!wrapper || !host || !mountTarget || wrapper.parentElement !== mountTarget) return;
    host({ preventScroll: true });
    onFocusRequestedRef.current?.();
  }, [focusRequested, mountTarget]);

  return null;
}

function createTerminalControls(
  term: GhosttyTerminal,
  onClear: () => void,
): {
  element: HTMLDivElement;
  dispose: () => void;
} {
  const container = document.createElement("div");
  container.className =
    "pointer-events-none absolute inset-y-0 right-2 z-(--z-raised) hidden flex-col items-center justify-center gap-2 pointer-coarse:flex";

  const buttonClass =
    "pointer-events-auto flex h-10 w-10 items-center justify-center rounded-full border border-border bg-surface/80 text-fg shadow-md backdrop-blur-sm active:bg-surface-2";

  const timers = new Set<number>();
  const makeScrollButton = (label: string, glyph: string, direction: -1 | 1) => {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.setAttribute("aria-label", label);
    btn.textContent = glyph;
    btn.className = buttonClass;
    // Don't steal focus from the terminal on tap.
    btn.addEventListener("mousedown", (e) => e.preventDefault());

    let timer: number | null = null;
    const stop = () => {
      if (timer != null) {
        clearInterval(timer);
        timers.delete(timer);
        timer = null;
      }
    };
    btn.addEventListener("pointerdown", (e) => {
      e.preventDefault();
      btn.setPointerCapture(e.pointerId);
      term.scrollLines(3 * direction);
      timer = window.setInterval(() => term.scrollLines(3 * direction), 100);
      timers.add(timer);
    });
    btn.addEventListener("pointerup", stop);
    btn.addEventListener("pointercancel", stop);
    btn.addEventListener("lostpointercapture", stop);
    return btn;
  };

  const clearBtn = document.createElement("button");
  clearBtn.type = "button";
  clearBtn.setAttribute("aria-label", "Clear screen");
  clearBtn.textContent = "⎚";
  clearBtn.className = buttonClass;
  clearBtn.addEventListener("mousedown", (e) => e.preventDefault());
  clearBtn.addEventListener("click", onClear);

  container.append(
    makeScrollButton("Scroll up", "▲", -1),
    clearBtn,
    makeScrollButton("Scroll down", "▼", 1),
  );

  return {
    element: container,
    dispose: () => {
      for (const t of timers) clearInterval(t);
      timers.clear();
    },
  };
}

let offscreenContainer: HTMLDivElement | null = null;
function getOffscreenContainer(): HTMLDivElement {
  if (offscreenContainer?.isConnected) return offscreenContainer;
  const div = document.createElement("div");
  div.style.position = "absolute";
  div.style.left = "-99999px";
  div.style.top = "-99999px";
  div.style.width = "640px";
  div.style.height = "400px";
  div.style.pointerEvents = "none";
  document.body.appendChild(div);
  offscreenContainer = div;
  return div;
}
