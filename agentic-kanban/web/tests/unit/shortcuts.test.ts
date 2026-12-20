import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { ACTIONS } from "../../src/keys/registry";
import { formatBinding } from "../../src/keys/serialize";

// Settings → Shortcuts shows the registry read-only, as native's Shortcuts
// page shows native/linux/src/shortcuts.rs. Every web action must carry
// native's label, group and binding.
const NATIVE = readFileSync(
  join(import.meta.dir, "../../../native/linux/src/shortcuts.rs"),
  "utf8",
);

type NativeAction = { label: string; group: string; binding: string };

function nativeActions(): Map<string, NativeAction> {
  const out = new Map<string, NativeAction>();
  const re =
    /id: "([^"]+)",\s*label: "([^"]+)",\s*group: "([^"]+)",\s*binding: (?:Binding::new\((true|false), (true|false), (true|false), (true|false), "([^"]+)"\)|PALETTE_BINDING)/g;
  for (const m of NATIVE.matchAll(re)) {
    const [, id, label, group, ctrl, alt, shift, meta, key] = m;
    const binding = key
      ? formatBinding({
          ctrl: ctrl === "true",
          alt: alt === "true",
          shift: shift === "true",
          meta: meta === "true",
          key,
        })
      : "Ctrl+K";
    out.set(id, { label, group, binding });
  }
  return out;
}

describe("shortcuts", () => {
  test("every web action matches native's label, group and binding", () => {
    const native = nativeActions();
    expect(native.size).toBeGreaterThanOrEqual(ACTIONS.length);
    for (const a of ACTIONS) {
      expect({ id: a.id, ...native.get(a.id) }).toEqual({
        id: a.id,
        label: a.label,
        group: a.group,
        binding: a.defaultBinding ? formatBinding(a.defaultBinding) : "",
      });
    }
  });

  test("web actions keep native's display order", () => {
    const order = [...nativeActions().keys()].filter((id) => ACTIONS.some((a) => a.id === id));
    expect(ACTIONS.map((a) => a.id)).toEqual(order);
  });
});
