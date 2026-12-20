import { Tab } from "../Tab";
import { TICKET_TABS, type TabId } from "./sessionTabs";

export function SessionTabBar({ tab, setTab }: { tab: TabId; setTab: (tab: TabId) => void }) {
  return (
    <nav aria-label="Ticket views" className="flex gap-5 border-b border-border px-5">
      {TICKET_TABS.map(({ id, label }) => (
        <Tab
          key={id}
          active={tab === id}
          onClick={() => setTab(id)}
          label={label}
          className={`pb-[9px] pt-3 ${tab === id ? "text-accent-500" : ""}`}
        />
      ))}
    </nav>
  );
}
