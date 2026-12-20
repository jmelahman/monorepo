import { useCallback, useState } from "react";

// The New board fields, matching native's NAME / REPOSITORY PATH / PROJECT
// DIRECTORY form.
export type BoardFormFields = {
  name: string;
  repo: string;
  projectDir: string;
};

const EMPTY: BoardFormFields = { name: "", repo: "", projectDir: "" };

// useBoardForm owns the New board form's field state. `reset` clears it after
// a board is created.
export function useBoardForm() {
  const [fields, setFields] = useState<BoardFormFields>(EMPTY);

  const update = useCallback(
    <K extends keyof BoardFormFields>(key: K, value: BoardFormFields[K]) => {
      setFields((prev) => ({ ...prev, [key]: value }));
    },
    [],
  );

  const reset = useCallback(() => setFields(EMPTY), []);

  const hasRepo = fields.repo.trim() !== "";

  return { fields, update, reset, hasRepo };
}
