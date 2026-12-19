import { createContext, useContext } from "react";
import { type BoardProgressStill, stillKey } from "./helpers";

export const ProgressSelection = createContext<{
  selected: ReadonlySet<string>;
  toggle: (key: string) => void;
} | null>(null);

export function StillCheckbox({
  item,
  version,
  inline = false,
}: {
  item: BoardProgressStill;
  version: string;
  inline?: boolean;
}) {
  const selection = useContext(ProgressSelection);
  if (!selection) return null;
  const key = stillKey(item);
  return (
    <label
      className={`${inline ? "" : "absolute top-2 right-2"} z-10 flex size-7 cursor-pointer items-center justify-center border border-border-strong bg-black/70`}
      onPointerDown={(e) => e.stopPropagation()}
    >
      <input
        type="checkbox"
        aria-label={`Select ${item.still.caption} (${version})`}
        checked={selection.selected.has(key)}
        onChange={() => selection.toggle(key)}
        className="size-4 cursor-pointer"
      />
    </label>
  );
}
