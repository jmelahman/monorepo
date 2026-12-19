import { boardsApi } from "./boards";
import { directorApi } from "./director";
import { jobsApi } from "./jobs";
import { pushApi } from "./push";
import { sessionFilesApi } from "./sessionFiles";
import { sessionsApi } from "./sessions";
import { settingsApi } from "./settings";
import { ticketsApi } from "./tickets";
import { usageApi } from "./usage";

export type { Board, BoardEnv, BoardState, Column, MergeConfig, SyncConfig } from "./boards";
export type {
  DirectorAct,
  DirectorAgent,
  DirectorBrief,
  DirectorJob,
  DirectorLimits,
  DirectorSettingsPatch,
  DirectorStatus,
  DirectorWorker,
  InboxItem,
  PauseState,
  QueueSummary,
  QueueWorker,
  Turn,
} from "./director";
export { ApiError, formatApiError, postError } from "./errors";
export { BOARD_EVENT_TYPES, subscribeBoard } from "./events";
export type { SubscribeOptions } from "./events";
export { attachmentUrl, jobOutputUrl, sessionPtyWsPath } from "./http";
export type { Job, Lab, LabParam } from "./jobs";
export { PUSH_EVENTS } from "./push";
export type { PushEvent } from "./push";
export type { PlanMeta, SessionDiff, SessionFile, SessionFileDiff } from "./sessionFiles";
export type {
  DiscoveredTask,
  DiscoverTasksResult,
  PRCheckEntry,
  PRChecks,
  PRDetail,
  PRReviewDecision,
  PRState,
  PortAllocation,
  Session,
  SessionSummary,
  TaskRun,
} from "./sessions";
export { PR_STATE_COLOR } from "./sessions";
export type {
  AppSettings,
  ConfigEntry,
  ConfigScope,
  ConfigView,
  Harness,
  Version,
} from "./settings";
export type {
  FileAttachment,
  FileEvent,
  FileNote,
  FileQuestion,
  FileTicket,
  ProgressStill,
  Ticket,
} from "./tickets";
export type { HarnessUsage, PlanUsage, UsageResponse, UsageTokens, UsageWorker } from "./usage";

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
