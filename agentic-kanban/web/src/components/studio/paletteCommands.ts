import type { Ticket } from "@/api/client";
import { ACTIONS } from "@/keys/registry";
import { formatBinding } from "@/keys/serialize";
import { getBinding } from "@/keys/storage";
import { ticketMatchesSearch } from "./boardFilter";

export const PAGES = [
  { view: "studio", label: "Studio" },
  { view: "progress", label: "Progress" },
  { view: "labs", label: "Labs" },
  { view: "insights", label: "Insights" },
  { view: "research", label: "Research" },
] as const;

export type TopView = (typeof PAGES)[number]["view"];
type Command = {
  label: string;
  keywords?: string;
  binding?: string;
  run?: () => void;
  resetPalette?: boolean;
};

export function paletteCommands({
  onPage,
  onBoard,
  projects,
  actions,
}: {
  onPage: (view: TopView) => void;
  onBoard: (id: string) => void;
  projects: readonly { id: string; label: string }[];
  actions: Readonly<Record<string, (() => void) | undefined>>;
}): Command[] {
  return [
    ...PAGES.map(({ view, label }) => ({ label: `Go to ${label}`, run: () => onPage(view) })),
    ...[
      ["view.board", "Board view"],
      ["view.ticket", "Ticket view"],
      ["director.open", "Open director panel"],
      ["terminal.open", "Open terminal panel"],
      ["director.start", "Start director"],
      ["director.stop", "Stop director"],
    ].map(([id, label]) => ({ label, run: actions[id] })),
    ...ACTIONS.map(({ id, label }) => {
      const binding = getBinding(id);
      return {
        label,
        keywords: id === "app.settings" ? "preferences" : undefined,
        binding: binding ? formatBinding(binding) : undefined,
        run: actions[id],
        resetPalette: id === "board.search",
      };
    }),
    // These are context-local bindings, not global web accelerators.
    {
      label: "Close the ticket sidebar or dialog",
      binding: "Esc",
      run: actions["studio.closeTicket"],
    },
    { label: "Copy terminal selection", binding: "Ctrl+Shift+C" },
    { label: "Paste into the terminal", binding: "Ctrl+Shift+V" },
    ...[...projects]
      .sort((a, b) => Number(a.id) - Number(b.id))
      .map(({ id, label }) => ({ label: `Switch to board: ${label}`, run: () => onBoard(id) })),
  ];
}

// Each query word must match; contiguous word prefixes beat substrings,
// which beat in-order character matches. Ignore repeated whitespace.
function fuzzyScore(text: string, query: string): number | null {
  const normalized = text.toLowerCase();
  const words = normalized.split(/\s+/);
  let score = 0;
  for (const token of query.split(/\s+/)) {
    if (words.includes(token)) continue;
    if (words.some((w) => w.startsWith(token))) score += 1;
    else if (normalized.includes(token)) score += 2;
    else {
      const chars = [...token];
      let i = 0;
      for (const ch of normalized) {
        if (ch === chars[i]) i++;
      }
      if (i !== chars.length) return null;
      score += 3;
    }
  }
  return score;
}

type SearchTicket = Pick<Ticket, "id" | "title" | "body" | "slug" | "board_id">;
export type PaletteResult =
  { kind: "command"; command: Command } | { kind: "ticket"; ticket: SearchTicket };

export function rankPalette(
  commands: readonly Command[],
  tickets: readonly SearchTicket[],
  input: string,
): PaletteResult[] {
  const query = input.trim().toLowerCase();
  const matches: PaletteResult[] = commands
    .flatMap((command) => {
      const score = query ? fuzzyScore(`${command.label} ${command.keywords ?? ""}`, query) : 0;
      return score === null ? [] : [{ command, score }];
    })
    .sort((a, b) => a.score - b.score)
    .map(({ command }) => ({ kind: "command", command }));
  const id = /^#?\d+$/.test(query) ? query.replace(/^#/, "") : null;
  const ticketMatches: PaletteResult[] = query
    ? tickets
        .filter((ticket) => ticketMatchesSearch(ticket, query))
        .sort((a, b) => Number(String(b.id) === id) - Number(String(a.id) === id) || b.id - a.id)
        .map((ticket) => ({ kind: "ticket", ticket }))
    : [];
  return id !== null ? [...ticketMatches, ...matches] : [...matches, ...ticketMatches];
}
