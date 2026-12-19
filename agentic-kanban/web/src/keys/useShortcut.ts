import { useEffect, useRef } from "react";
import { register } from "./dispatcher";

export function useShortcut(
  actionId: string,
  handler: () => void,
  options: { enabled?: boolean; when?: (event: KeyboardEvent) => boolean } = {},
): void {
  const enabled = options.enabled ?? true;
  const latest = useRef({ handler, when: options.when });
  latest.current = { handler, when: options.when };

  useEffect(() => {
    if (!enabled) return;
    return register(
      actionId,
      () => latest.current.handler(),
      (event) => latest.current.when?.(event) ?? true,
    );
  }, [actionId, enabled]);
}
