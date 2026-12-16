import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, formatApiError } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { Button } from "../Button";
import { Modal } from "../Modal";

// BriefEditor edits the director's brief, .board/director.md, over the
// Settings modal: native's brief editor (director_prefs.rs). It loads the
// file fresh each time it opens and writes it whole on Save.
export function BriefEditor({
  boardId,
  open,
  onClose,
}: {
  boardId: number;
  open: boolean;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const briefQ = useQuery({
    queryKey: ["director-brief", boardId],
    queryFn: () => api.directorBrief(boardId),
    enabled: open,
    staleTime: 0,
    gcTime: 0,
  });
  // The user's edits, or null until they type: the editor shows the file.
  const [text, setText] = useState<string | null>(null);
  const close = () => {
    setText(null);
    onClose();
  };

  const saveMut = useMutation({
    mutationFn: (t: string) => api.putDirectorBrief(boardId, t),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.director(boardId) });
      close();
    },
  });

  const brief = briefQ.data;
  const path = brief?.path || ".board/director.md";
  const value = text ?? brief?.text ?? "";
  const error = briefQ.error ?? saveMut.error;

  return (
    <Modal open={open} onClose={close} title="Brief" busy={saveMut.isPending} wide>
      <div className="flex flex-col gap-3 px-6 pb-6">
        <div className="-mt-2 font-mono text-[12px] text-fg-muted" data-brief-path>
          {brief && !brief.exists ? `${path} · not written yet` : path}
        </div>
        <textarea
          aria-label="Brief"
          className="h-[380px] max-h-[60vh] w-full resize-y border border-border-strong bg-bg p-3 font-mono text-[13px] leading-relaxed text-fg outline-none focus:border-accent-500"
          value={value}
          disabled={briefQ.isLoading}
          spellCheck={false}
          onChange={(e) => setText(e.target.value)}
        />
        <div className="text-[13px] text-fg-muted">
          The director reads this when it starts and whenever it looks again.
        </div>
        {error && <div className="font-mono text-[12px] text-danger">{formatApiError(error)}</div>}
        <div className="flex items-center justify-end gap-2">
          <Button type="button" variant="ghost" onClick={close} disabled={saveMut.isPending}>
            Cancel
          </Button>
          <Button
            type="button"
            variant="primary"
            disabled={briefQ.isLoading || !!briefQ.error || saveMut.isPending}
            pending={saveMut.isPending}
            idleLabel="Save"
            pendingLabel="Saving…"
            onClick={() => saveMut.mutate(value)}
          />
        </div>
      </div>
    </Modal>
  );
}
