import { Tab } from "../Tab";
import type { TabId } from "./sessionTabs";

type SessionTabBarProps = {
  tab: TabId;
  setTab: (tab: TabId) => void;
  studioMode: boolean;
  hasWorktree: boolean;
  hasPlans: boolean;
};

export function SessionTabBar({
  tab,
  setTab,
  studioMode,
  hasWorktree,
  hasPlans,
}: SessionTabBarProps) {
  const tabClass = (active: boolean) =>
    `pb-[9px] pt-3 ${studioMode && active ? "text-accent-500" : ""}`;

  return (
    <nav aria-label="Ticket views" className="flex gap-5 border-b border-border px-5">
      <Tab
        active={tab === "agent"}
        onClick={() => setTab("agent")}
        label="Agent"
        className={tabClass(tab === "agent")}
      />
      <Tab
        active={tab === "shell"}
        onClick={() => setTab("shell")}
        label="Terminal"
        className={tabClass(tab === "shell")}
      />
      {(studioMode || hasWorktree) && (
        <Tab
          active={tab === "diff"}
          onClick={() => setTab("diff")}
          label="Diff"
          className={tabClass(tab === "diff")}
        />
      )}
      <Tab
        active={tab === "tasks"}
        onClick={() => setTab("tasks")}
        label="Tasks"
        className={tabClass(tab === "tasks")}
      />
      {hasPlans && (
        <Tab
          active={tab === "plans"}
          onClick={() => setTab("plans")}
          label="Plans"
          className={tabClass(tab === "plans")}
        />
      )}
      <Tab
        active={tab === "info"}
        onClick={() => setTab("info")}
        label="Info"
        className={tabClass(tab === "info")}
      />
    </nav>
  );
}
