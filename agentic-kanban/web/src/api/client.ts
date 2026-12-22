import { boardsApi } from "./boards";
import { directorApi } from "./director";
import { jobsApi } from "./jobs";
import { pushApi } from "./push";
import { sessionFilesApi } from "./sessionFiles";
import { sessionsApi } from "./sessions";
import { settingsApi } from "./settings";
import { ticketsApi } from "./tickets";
import { usageApi } from "./usage";

export type { Board, Column } from "./boards";
export type {
  DirectorAct,
  DirectorAgent,
  DirectorSettingsPatch,
  DirectorStatus,
  InboxItem,
  PauseState,
  QueueSummary,
  QueueWorker,
  WorkerLimit,
  WorkerLimitsPatch,
} from "./director";
export { ApiError, formatApiError, isPreparing, postError } from "./errors";
export { BOARD_EVENT_TYPES, subscribeBoard } from "./events";
export { attachmentUrl, sessionPtyWsPath } from "./http";
export type { Job } from "./jobs";
export { PUSH_EVENTS } from "./push";
export type { PushEvent } from "./push";
export type { PRDetail, Session, TaskRun } from "./sessions";
export type {
  FileAttachment,
  FileNote,
  ProgressStill,
  Ticket,
  TicketProgress,
  TicketUsage,
  UsageSplit,
  UsageTotals,
} from "./tickets";
export type { HarnessUsage, PlanUsage, UsageResponse, UsageWorker } from "./usage";

export const api = {
  ...boardsApi,
  ...ticketsApi,
  ...directorApi,
  ...usageApi,
  ...jobsApi,
  ...sessionsApi,
  ...sessionFilesApi,
  ...settingsApi,
  ...pushApi,
};
