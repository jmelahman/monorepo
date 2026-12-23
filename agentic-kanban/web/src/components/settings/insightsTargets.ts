import type { InsightsKpi, InsightsTargets } from "@/api/insights";

export type TargetId = keyof InsightsTargets;

/** One target as the user types it: `scale` turns the field into the API's unit. */
export type TargetField = {
  id: TargetId;
  label: string;
  unit: string;
  scale: number;
  decimals: number;
  max: number;
  /** Zero means nothing for a cost or a time. */
  zero: boolean;
};

export const TARGET_FIELDS: readonly TargetField[] = [
  {
    id: "cost",
    label: "Cost of a done ticket",
    unit: "$ or less",
    scale: 1,
    decimals: 2,
    max: 10_000,
    zero: false,
  },
  {
    id: "speed",
    label: "Typical time from Doing to Done",
    unit: "minutes or less",
    scale: 60,
    decimals: 0,
    max: 129_600,
    zero: false,
  },
  {
    id: "first_pass",
    label: "Passed review the first time",
    unit: "% or more",
    scale: 0.01,
    decimals: 0,
    max: 100,
    zero: true,
  },
  {
    id: "follow_up",
    label: "Needed a later fix",
    unit: "% or less",
    scale: 0.01,
    decimals: 0,
    max: 100,
    zero: true,
  },
  {
    id: "friction",
    label: "Lost per hour worked",
    unit: "minutes or less",
    scale: 1,
    decimals: 1,
    max: 60,
    zero: true,
  },
];

/** The saved target as the field shows it; empty for none. */
export function targetText(f: TargetField, value: number | null): string {
  return value === null ? "" : String(+(value / f.scale).toFixed(2));
}

/** Reads a field: empty is no target (null), anything out of range is undefined. */
export function parseTarget(f: TargetField, text: string): number | null | undefined {
  const s = text.trim();
  if (s === "") return null;
  if (!/^\d{1,6}(\.\d{1,2})?$/.test(s)) return undefined;
  const n = Number(s);
  if (n > f.max || (n === 0 && !f.zero)) return undefined;
  return +(n * f.scale).toFixed(6);
}

/**
 * Targets to start from: the current values of the KPIs that have none yet.
 * One that stands on too little, or is measured another way, is left out.
 */
export function targetsFrom(cards: InsightsKpi[], now: InsightsTargets): Partial<InsightsTargets> {
  const out: Partial<InsightsTargets> = {};
  for (const f of TARGET_FIELDS) {
    const k = cards.find((c) => c.id === f.id);
    if (!k || k.value === null || k.kind === "minutes" || k.sample < k.sample_needed) continue;
    if (now[f.id] !== null) continue;
    const value = parseTarget(f, (k.value / f.scale).toFixed(f.decimals));
    if (value != null) out[f.id] = value;
  }
  return out;
}
