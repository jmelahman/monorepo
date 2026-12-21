import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { ApiError, api, type InboxItem } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useToast } from "@/toast";

// questionKey tells one question from the next one asked on the same ticket.
export function questionKey(q: InboxItem): string {
  return `${q.slug}\n${q.asked}`;
}

export type Answered = { item: InboxItem; answer: string; index: number; delivered: boolean };

export function answerErrorMessage(err: unknown): string {
  if (err instanceof ApiError && err.message.includes("no open question")) {
    return "That question was already answered.";
  }
  return "Your answer was not sent. Please try again.";
}

// useAnswer sends answers one at a time and keeps the last one on screen until
// it is dismissed. A second tap while one is in flight does nothing.
export function useAnswer(boardId: number) {
  const qc = useQueryClient();
  const { push } = useToast();
  const inFlight = useRef(false);
  const [answered, setAnswered] = useState<Answered | null>(null);
  // Answered questions, so a poll that started earlier can't bring one back.
  const [settled, setSettled] = useState<ReadonlySet<string>>(() => new Set());

  const mut = useMutation({
    mutationFn: ({ item, answer }: { item: InboxItem; answer: string; index: number }) =>
      api.answerQuestion(boardId, item.slug, answer),
    // This hook words the error itself: one toast, not the global one too.
    meta: { ownError: true },
    onSuccess: (data, { item, answer, index }) => {
      setSettled((prev) => new Set(prev).add(questionKey(item)));
      setAnswered({ item, answer, index, delivered: data.director_notified !== false });
      void qc.invalidateQueries({ queryKey: queryKeys.inbox(boardId) });
      void qc.invalidateQueries({ queryKey: queryKeys.fileTicket(boardId, item.slug) });
    },
    onError: (e) => {
      push("error", answerErrorMessage(e));
      void qc.invalidateQueries({ queryKey: queryKeys.inbox(boardId) });
    },
    onSettled: () => {
      inFlight.current = false;
    },
  });

  return {
    answered,
    settled,
    sending: mut.isPending,
    dismiss: () => setAnswered(null),
    answer: (item: InboxItem, answer: string, index: number) => {
      if (inFlight.current) return;
      inFlight.current = true;
      mut.mutate({ item, answer, index });
    },
  };
}
