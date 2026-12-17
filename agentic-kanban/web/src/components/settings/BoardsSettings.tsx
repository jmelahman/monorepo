import type { Board } from "@/api/client";
import { Button } from "../Button";

// BoardsSettings is Settings → Boards: the per-board actions that used to live
// in the legacy board header (new board, board settings, archived tickets).
export function BoardsSettings({
  boards,
  onNewBoard,
  onOpenBoardSettings,
  onOpenArchived,
}: {
  boards: Board[];
  onNewBoard: () => void;
  onOpenBoardSettings: (board: Board) => void;
  onOpenArchived: (board: Board) => void;
}) {
  return (
    <div className="flex flex-col gap-4" data-settings-section="boards">
      <div className="flex items-center gap-3">
        <div className="min-w-0 flex-1">
          <div className="text-fg">Boards</div>
          <div className="text-[13px] text-fg-muted">
            Create a board, edit its repository and director settings, or restore archived tickets.
          </div>
        </div>
        <Button type="button" variant="primary" onClick={onNewBoard}>
          New board
        </Button>
      </div>

      {boards.length === 0 ? (
        <p className="text-sm text-fg-muted">No boards yet.</p>
      ) : (
        <ul className="flex flex-col divide-y divide-border border border-border">
          {boards.map((board) => (
            <li key={board.id} className="flex items-center gap-3 px-3 py-2.5">
              <div className="min-w-0 flex-1">
                <div className="truncate text-fg">{board.name}</div>
                <div className="truncate font-mono text-[12px] text-fg-muted">
                  {board.slug}
                  {board.project_dir ? ` · ${board.project_dir}` : ""}
                </div>
              </div>
              <div className="flex shrink-0 gap-2">
                <Button
                  type="button"
                  variant="neutral"
                  size="sm"
                  onClick={() => onOpenArchived(board)}
                  aria-label={`Archived tickets for ${board.name}`}
                >
                  Archived
                </Button>
                <Button
                  type="button"
                  variant="neutral"
                  size="sm"
                  onClick={() => onOpenBoardSettings(board)}
                  aria-label={`Board settings for ${board.name}`}
                >
                  Settings
                </Button>
              </div>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
