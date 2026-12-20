import { createContext, useContext } from "react";
import { type BoardProgressStill, stillKey } from "./helpers";

export const ProgressSelection = createContext<{
  selected: ReadonlySet<string>;
  toggle: (key: string) => void;
} | null>(null);

// The outline marking a still preview card whose still is selected.
export const stillSelectedClass = "ring-2 ring-fg";

// useStillSelect gives one still preview card its select-mode behavior: in
// select mode a click anywhere on the card toggles the still's selection
// (instead of the card's normal action — opening the camera, picking A/B,
// dragging the wipe), and a selected card gets the selected outline.
// Outside select mode `onClick` is undefined and the card behaves as before.
// The checkbox stays the focusable, keyboard-accessible indicator; its own
// clicks are stopped there so the card doesn't toggle twice.
export function useStillSelect(item: BoardProgressStill) {
  const selection = useContext(ProgressSelection);
  const key = stillKey(item);
  return {
    selecting: selection != null,
    selected: selection?.selected.has(key) ?? false,
    onClick: selection ? () => selection.toggle(key) : undefined,
  };
}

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
    // The label only stops the card's select-mode click so the checkbox
    // toggles exactly once; the input inside is the keyboard control.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-noninteractive-element-interactions
    <label
      className={`${inline ? "" : "absolute top-2 right-2"} z-10 flex size-7 cursor-pointer items-center justify-center border border-border-strong bg-black/70`}
      onPointerDown={(e) => e.stopPropagation()}
      onClick={(e) => e.stopPropagation()}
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
