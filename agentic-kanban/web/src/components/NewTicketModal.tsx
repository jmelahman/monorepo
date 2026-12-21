import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { Button } from "@/components/Button";
import { FormField } from "@/components/FormField";
import { Modal } from "@/components/Modal";

export function NewTicketModal({
  boardId,
  columnId,
  onClose,
  onCreated,
}: {
  boardId: number | null;
  columnId: number | null;
  onClose: () => void;
  onCreated: (ticketId: number, boardId: number) => void;
}) {
  const qc = useQueryClient();
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const titleInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    titleInputRef.current?.focus();
  }, []);

  const createMut = useMutation({
    mutationFn: (input: { boardId: number; columnId: number; title: string; body?: string }) =>
      api.createTicket(input.boardId, {
        column_id: input.columnId,
        title: input.title,
        ...(input.body ? { body: input.body } : {}),
      }),
    // Wait for the refetch so the new ticket is in the cache before the
    // caller opens its ticket pane.
    onSuccess: async (ticket, vars) => {
      await qc.refetchQueries({ queryKey: queryKeys.board(vars.boardId) });
      onCreated(ticket.id, vars.boardId);
      onClose();
    },
  });

  const canSubmit =
    title.trim().length > 0 && boardId != null && columnId != null && !createMut.isPending;

  function submit() {
    if (!canSubmit || boardId == null || columnId == null) return;
    const body = description.trim();
    createMut.mutate({ boardId, columnId, title: title.trim(), ...(body ? { body } : {}) });
  }

  return (
    <Modal open onClose={onClose} title="New ticket" busy={createMut.isPending}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
        className="flex flex-col gap-3 p-3 text-sm"
      >
        <FormField label="Title">
          <input
            ref={titleInputRef}
            className="rounded bg-surface-2 px-2 py-1"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            disabled={createMut.isPending}
            placeholder="ticket title"
          />
        </FormField>
        <FormField label="Description" hint="Optional">
          <textarea
            className="min-h-24 resize-y rounded bg-surface-2 px-2 py-1"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            disabled={createMut.isPending}
            placeholder="optional description"
            rows={4}
          />
        </FormField>
        <div className="flex justify-end gap-2 pt-1">
          <Button type="button" variant="ghost" onClick={onClose} disabled={createMut.isPending}>
            Cancel
          </Button>
          <Button
            type="submit"
            variant="primary"
            disabled={!canSubmit}
            pending={createMut.isPending}
            idleLabel="Create"
            pendingLabel="Creating…"
          />
        </div>
      </form>
    </Modal>
  );
}
