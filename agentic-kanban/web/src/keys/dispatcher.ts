import { ACTIONS } from "./registry";
import { matchEvent } from "./serialize";
import { getBinding } from "./storage";

type Handler = () => void;

type Registration = { handler: Handler; when?: (event: KeyboardEvent) => boolean };

const handlers = new Map<string, Set<Registration>>();
let listening = false;

export function isEditableTarget(el: EventTarget | null): boolean {
  if (!(el instanceof Element)) return false;
  const tag = el.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
  if ((el as HTMLElement).isContentEditable) return true;
  if (el.closest('[role="textbox"]')) return true;
  return false;
}

export function hasShortcut(id: string): boolean {
  return (handlers.get(id)?.size ?? 0) > 0;
}

// Palette execution does not synthesize a key event or depend on its binding.
export function runShortcut(id: string): void {
  for (const { handler } of [...(handlers.get(id) ?? [])]) handler();
}

function onKeyDown(e: KeyboardEvent): void {
  if (document.querySelector("dialog[data-command-palette][open]")) return;
  // Skip while a binding-capture button is recording so the user can press
  // any combination — including ones that match existing actions.
  if (e.target instanceof Element && e.target.getAttribute("data-keybind-capture") === "true") {
    return;
  }
  const editable = isEditableTarget(e.target);
  for (const action of ACTIONS) {
    const set = handlers.get(action.id);
    if (!set || set.size === 0) continue;
    const binding = getBinding(action.id);
    if (!binding) continue;
    if (!matchEvent(e, binding)) continue;
    // Skip when typing into an editable element unless the binding uses
    // Ctrl or Meta — those modifiers can't be confused with text input.
    if (editable && !binding.ctrl && !binding.meta) return;
    const active = [...set].filter(({ when }) => !when || when(e));
    if (!active.length) continue;
    e.preventDefault();
    e.stopPropagation();
    for (const { handler } of active) handler();
    return;
  }
}

function ensureListening(): void {
  if (listening) return;
  // Capture phase: terminals (xterm) call stopPropagation on keydown, so a
  // bubble listener on window would never see those keys.
  window.addEventListener("keydown", onKeyDown, { capture: true });
  listening = true;
}

export function register(
  actionId: string,
  handler: Handler,
  when?: Registration["when"],
): () => void {
  const entry = { handler, when };
  let set = handlers.get(actionId);
  if (!set) {
    set = new Set();
    handlers.set(actionId, set);
  }
  set.add(entry);
  ensureListening();
  return () => {
    const s = handlers.get(actionId);
    if (s) s.delete(entry);
  };
}
