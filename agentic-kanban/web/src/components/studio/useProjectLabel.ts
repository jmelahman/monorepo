import { useQuery } from "@tanstack/react-query";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { directorBoard, directors, projectLabel } from "../studioHelpers";

// useProjectLabel names the board a question came from. The inbox spans every
// board, so a ticket title alone does not identify one.
export function useProjectLabel(boardId: number): string {
  const boards = useQuery({ queryKey: queryKeys.boards, queryFn: api.listBoards }).data ?? [];
  const board = boards.find((b) => b.id === boardId);
  return board ? projectLabel(board, directorBoard(directors(boards))) : "";
}
