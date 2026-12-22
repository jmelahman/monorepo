import type { WorkerLimit } from "@/api/client";

// parseLimit reads a limit field: empty is no limit (null), anything but a
// whole number is invalid (undefined).
export function parseLimit(text: string): number | null | undefined {
  const s = text.trim();
  if (s === "") return null;
  const n = /^\d{1,6}$/.test(s) ? Number(s) : undefined;
  return n;
}

// limitText is the count beside a field, such as "3 running" or
// "4/4 running · full".
export function limitText({ used, limit }: WorkerLimit): string {
  if (limit == null) return `${used} running`;
  return `${used}/${limit} running${used >= limit ? " · full" : ""}`;
}
