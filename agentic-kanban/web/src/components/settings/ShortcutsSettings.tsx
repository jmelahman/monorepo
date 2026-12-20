import { ACTIONS } from "@/keys/registry";
import { formatBinding } from "@/keys/serialize";
import type { Action } from "@/keys/types";

// ShortcutsSettings is Settings → Shortcuts, native's read-only table
// (build_shortcuts_section in native/linux/src/ui/dialogs.rs): each group's
// actions with their fixed key combination.
export function ShortcutsSettings() {
  const groups: [string, Action[]][] = [];
  for (const a of ACTIONS) {
    const group = groups.find(([name]) => name === a.group);
    if (group) group[1].push(a);
    else groups.push([a.group, [a]]);
  }

  return (
    <div className="flex flex-col gap-4" data-settings-section="shortcuts">
      <p className="text-[13px] text-fg-muted">
        Read-only; shortcuts use the web app&apos;s default bindings.
      </p>
      {groups.map(([group, actions]) => (
        <section key={group} className="flex flex-col gap-1" aria-label={group}>
          <h3 className="text-[10.5px] tracking-[0.04em] text-fg-muted uppercase">{group}</h3>
          {actions.map((a) => (
            <div key={a.id} className="flex items-center gap-3 py-0.5" data-shortcut={a.id}>
              <span className="flex-1 text-fg">{a.label}</span>
              <kbd className="font-mono text-xs text-fg-soft">
                {a.defaultBinding ? formatBinding(a.defaultBinding) : "—"}
              </kbd>
            </div>
          ))}
        </section>
      ))}
    </div>
  );
}
