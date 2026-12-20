export const TICKET_TABS = [
  { id: "agent", label: "Agent" },
  { id: "shell", label: "Terminal" },
  { id: "diff", label: "Diff" },
  { id: "tasks", label: "Tasks" },
  { id: "info", label: "Info" },
] as const;

export type TabId = (typeof TICKET_TABS)[number]["id"];
