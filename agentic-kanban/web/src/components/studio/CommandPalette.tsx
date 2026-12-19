/* oxlint-disable jsx-a11y/prefer-tag-over-role, jsx-a11y/click-events-have-key-events -- ARIA combobox with a custom listbox; the query input owns keyboard navigation. */
import { useId, useLayoutEffect, useRef, useState } from "react";
import type { Board } from "@/api/client";
import { rankPalette, type PaletteResult } from "./paletteCommands";
import { useBoardTickets } from "./useBoardFilterOptions";

export function CommandPalette({
  boards,
  commands,
  onClose,
  onTicket,
}: {
  boards: Board[];
  commands: Parameters<typeof rankPalette>[0];
  onClose: () => void;
  onTicket: (boardId: number, ticketId: number) => void;
}) {
  const [query, setQuery] = useState("");
  const [selection, setSelection] = useState(0);
  const dialog = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const listId = useId();
  const results = rankPalette(commands, useBoardTickets(boards, true), query);
  const selected = Math.min(selection, results.length - 1);

  useLayoutEffect(() => {
    const el = dialog.current!;
    el.showModal();
    input.current?.focus();
    return () => el.close();
  }, []);

  useLayoutEffect(() => {
    if (selected >= 0) list.current?.children[selected]?.scrollIntoView({ block: "nearest" });
  }, [selected, query]);

  const close = () => {
    dialog.current?.close();
    onClose();
  };
  const updateQuery = (value: string) => {
    setQuery(value);
    setSelection(0);
    if (list.current) list.current.scrollTop = 0;
  };
  const activate = (result: PaletteResult | undefined) => {
    if (!result) return;
    if (result.kind === "ticket") {
      close();
      onTicket(result.ticket.board_id, result.ticket.id);
    } else if (result.command.resetPalette) {
      updateQuery("");
    } else if (result.command.run) {
      close();
      result.command.run();
    }
  };

  return (
    <dialog
      ref={dialog}
      data-command-palette
      aria-label="Command palette"
      className="m-auto w-[520px] max-w-[calc(100%-2rem)] border border-border-strong bg-surface font-mono text-[13px] text-fg backdrop:bg-black/70"
      onCancel={(e) => {
        e.preventDefault();
        close();
      }}
      onPointerDown={(e) => {
        if (e.target === e.currentTarget) close();
      }}
    >
      <div>
        <input
          ref={input}
          role="combobox"
          aria-label="Search tickets and commands"
          aria-autocomplete="list"
          aria-expanded="true"
          aria-controls={listId}
          aria-activedescendant={selected >= 0 ? `${listId}-${selected}` : undefined}
          placeholder="Search tickets and commands…"
          className="h-10 w-full border-b border-border bg-bg px-3 outline-none"
          value={query}
          onChange={(e) => updateQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing) return;
            if (e.key === "Tab") {
              e.preventDefault();
            } else if (e.key === "Escape") {
              e.preventDefault();
              e.stopPropagation();
              close();
            } else if (e.key === "ArrowUp" || e.key === "ArrowDown") {
              e.preventDefault();
              if (results.length > 0) {
                setSelection(
                  (selected + (e.key === "ArrowDown" ? 1 : -1) + results.length) % results.length,
                );
              }
            } else if (e.key === "Enter") {
              e.preventDefault();
              activate(results[selected]);
            }
          }}
        />
        {/* A combobox listbox keeps DOM focus on the query, not on individual options. */}
        <div
          id={listId}
          ref={list}
          role="listbox"
          aria-label="Results"
          className="max-h-[min(320px,60dvh)] overflow-auto"
        >
          {results.map((result, i) => {
            const command = result.kind === "command" ? result.command : null;
            const unavailable = command !== null && !command.run && !command.resetPalette;
            return (
              <div
                key={result.kind === "ticket" ? result.ticket.id : `command-${i}`}
                id={`${listId}-${i}`}
                role="option"
                tabIndex={-1}
                aria-selected={selected === i}
                aria-disabled={unavailable}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => activate(result)}
                className={`flex h-[38px] items-center justify-between gap-3 px-3 ${unavailable ? "text-fg-dim" : "cursor-pointer"} ${selected === i ? "bg-accent-500/20" : "hover:bg-surface-2"}`}
              >
                <span className="truncate">
                  {result.kind === "ticket" ? result.ticket.title : result.command.label}
                </span>
                <span className="shrink-0 text-[12px] text-fg-muted">
                  {result.kind === "ticket" ? `#${result.ticket.id}` : command?.binding}
                </span>
              </div>
            );
          })}
        </div>
        {!results.length && (
          <p className="flex h-[38px] items-center px-3 text-fg-muted">No results</p>
        )}
      </div>
    </dialog>
  );
}
