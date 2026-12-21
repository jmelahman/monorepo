import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { ApiError, api, type InboxItem } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { ScalarStore, useScalarStore } from "@/store";
import { useToast } from "@/toast";
import { ticketKey } from "../studioHelpers";

// questionKey tells one question from the next one asked on the same ticket.
export function questionKey(q: Pick<InboxItem, "board_id" | "slug" | "asked">): string {
  return `${ticketKey(q.board_id, q.slug)}\n${q.asked}`;
}

// A question can be on screen in two places at once (the inbox and its
// ticket), so what has been sent and settled is shared between them.
const sendingQuestions = new Set<string>();
// Answered questions, so a poll that started earlier can't bring one back.
const settledStore = new ScalarStore<ReadonlySet<string>>(new Set());

export type Answered = { item: InboxItem; answer: string; index: number; delivered: boolean };

export function answerErrorMessage(err: unknown): string {
  if (err instanceof ApiError && err.message.includes("no open question")) {
    return "That question was already answered.";
  }
  return "Your answer was not sent. Please try again.";
}

// useAnswer sends answers one at a time and keeps the last one on screen until
// it is dismissed. A second tap while one is in flight does nothing.
export function useAnswer() {
  const qc = useQueryClient();
  const { push } = useToast();
  const inFlight = useRef(false);
  const [answered, setAnswered] = useState<Answered | null>(null);
  const settled = useScalarStore(settledStore);

  const mut = useMutation({
    mutationFn: ({ item, answer }: { item: InboxItem; answer: string; index: number }) =>
      api.answerQuestion(item.board_id, item.slug, answer),
    // This hook words the error itself: one toast, not the global one too.
    meta: { ownError: true },
    onSuccess: (data, { item, answer, index }) => {
      settledStore.set((prev) => new Set(prev).add(questionKey(item)));
      setAnswered({ item, answer, index, delivered: data.director_notified !== false });
      void qc.invalidateQueries({ queryKey: queryKeys.inbox });
      void qc.invalidateQueries({ queryKey: queryKeys.fileTicket(item.board_id, item.slug) });
    },
    onError: (e) => {
      push("error", answerErrorMessage(e));
      void qc.invalidateQueries({ queryKey: queryKeys.inbox });
    },
    onSettled: (_data, _err, { item }) => {
      inFlight.current = false;
      sendingQuestions.delete(questionKey(item));
    },
  });

  return {
    answered,
    settled,
    sending: mut.isPending,
    dismiss: () => setAnswered(null),
    answer: (item: InboxItem, answer: string, index: number) => {
      const key = questionKey(item);
      if (inFlight.current || sendingQuestions.has(key)) return;
      inFlight.current = true;
      sendingQuestions.add(key);
      mut.mutate({ item, answer, index });
    },
  };
}
