import { request } from "./http";

// Notification kinds a device can opt into (internal/push Events).
export const PUSH_EVENTS = ["awaiting_perm", "finished", "error"] as const;
export type PushEvent = (typeof PUSH_EVENTS)[number];

export const pushApi = {
  // Web Push. The subscription body is PushSubscription.toJSON() plus the
  // notification kinds this device wants; see internal/api/push.go.
  getVapidKey: () => request<{ public_key: string }>("/api/push/vapid-key"),
  putPushSubscription: (sub: PushSubscriptionJSON, events: PushEvent[]) =>
    request<{ endpoint: string; events: PushEvent[] }>("/api/push/subscription", {
      method: "PUT",
      body: JSON.stringify({ ...sub, events }),
    }),
  deletePushSubscription: (endpoint: string) =>
    request<void>("/api/push/subscription", {
      method: "DELETE",
      body: JSON.stringify({ endpoint }),
    }),
  testPush: (endpoint: string) =>
    request<void>("/api/push/test", { method: "POST", body: JSON.stringify({ endpoint }) }),
};
