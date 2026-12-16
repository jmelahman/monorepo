import { formatBinding } from "@/keys/serialize";
import { getBinding } from "@/keys/storage";

// BoardPlaceholder holds the BOARD side of the main area until the merged
// Board view lands (web/STUDIO_PLAN.md, ticket 3).
export function BoardPlaceholder({ onShowTickets }: { onShowTickets: () => void }) {
  const key = getBinding("studio.mainView");
  return (
    <section
      aria-label="Board"
      className="flex min-h-0 min-w-0 flex-1 flex-col items-center justify-center gap-3 font-mono text-[13px] text-fg-muted"
    >
      <p className="uppercase tracking-[0.08em] text-fg">Board view</p>
      <p>Every project's columns side by side are on the way.</p>
      <button
        type="button"
        onClick={onShowTickets}
        className="border border-accent-500/60 px-3 py-1 text-accent-500 hover:bg-accent-500/15"
      >
        Show the ticket view{key ? ` (${formatBinding(key)})` : ""}
      </button>
    </section>
  );
}
