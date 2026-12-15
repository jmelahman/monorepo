import { type RefObject, useLayoutEffect } from "react";

// useAutoGrow sizes a textarea to its content, up to maxFraction of the
// container's height; past that the textarea scrolls inside. It re-measures
// when the value changes and when the container is resized.
export function useAutoGrow(
  textarea: RefObject<HTMLTextAreaElement | null>,
  container: RefObject<HTMLElement | null>,
  value: string,
  maxFraction = 0.5,
) {
  useLayoutEffect(() => {
    const el = textarea.current;
    const box = container.current;
    if (!el || !box) return;
    const fit = () => {
      const max = Math.max(box.clientHeight * maxFraction, 0);
      el.style.setProperty("height", "auto");
      const want = el.scrollHeight;
      const capped = max > 0 && want > max;
      el.style.setProperty("height", `${capped ? max : want}px`);
      el.style.setProperty("overflow-y", capped ? "auto" : "hidden");
    };
    fit();
    const ro = new ResizeObserver(fit);
    ro.observe(box);
    return () => ro.disconnect();
  }, [textarea, container, value, maxFraction]);
}
