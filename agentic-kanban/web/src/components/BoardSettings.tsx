import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { api, type Board } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useBoardForm } from "@/hooks/useBoardForm";
import { useToast } from "@/toast";
import { Button } from "./Button";
import { DirectorAgentSwitch } from "./studio/DirectorAgentSwitch";
import { FormField, FormInput } from "./FormField";
import { ConfirmModal, Modal } from "./Modal";
import { Tab } from "./Tab";

type BoardSettingsTab = "general" | "director" | "git" | "env" | "danger";

function fieldsFromBoard(board: Board) {
  return {
    name: board.name,
    repo: board.repo_path,
    mount: board.mount_path,
    projectDir: board.project_dir,
    worktreeRoot: board.worktree_root,
    base: board.base_branch,
    branchPrefix: board.branch_prefix,
    gitAuthorName: board.git_author_name,
    gitAuthorEmail: board.git_author_email,
  };
}

// BoardEnvEditor manages the write-only per-board env vars. The server only
// ever returns key names — values can be (over)written or deleted, never read
// back — so rows render a masked placeholder instead of the stored value.
// Changes apply immediately per operation (no shared save button).
function BoardEnvEditor({ boardId, active }: { boardId: number; active: boolean }) {
  const qc = useQueryClient();
  const { push } = useToast();
  const [newKey, setNewKey] = useState("");
  const [newValue, setNewValue] = useState("");

  const envQuery = useQuery({
    queryKey: queryKeys.boardEnv(boardId),
    queryFn: () => api.listBoardEnv(boardId),
    enabled: active,
  });
  const keys = envQuery.data?.keys ?? [];

  const patchMut = useMutation({
    mutationFn: (input: { set?: Record<string, string>; unset?: string[] }) =>
      api.patchBoardEnv(boardId, input),
    onSuccess: (data, input) => {
      qc.setQueryData(queryKeys.boardEnv(boardId), data);
      if (input.set) {
        push("success", `Set ${Object.keys(input.set).join(", ")}.`);
        setNewKey("");
        setNewValue("");
      } else {
        push("success", `Removed ${(input.unset ?? []).join(", ")}.`);
      }
    },
  });

  const trimmedKey = newKey.trim();
  const overwriting = keys.includes(trimmedKey);
  const canAdd = trimmedKey !== "" && !patchMut.isPending;

  return (
    <div className="flex flex-col gap-3">
      <p className="text-xs text-fg-muted">
        Environment variables injected into this board's session containers, e.g. API keys for MCP
        servers the agent uses. Values are encrypted at rest and write-only: they can't be viewed
        after saving, only overwritten or removed. Changes take effect the next time a session
        starts or restarts.
      </p>
      {envQuery.isLoading && <p className="text-xs text-fg-muted">loading…</p>}
      {keys.length > 0 && (
        <ul className="flex flex-col divide-y divide-border rounded border border-border">
          {keys.map((key) => (
            <li key={key} className="flex items-center gap-2 px-3 py-2">
              <span className="font-mono text-xs">{key}</span>
              <span className="font-mono text-xs text-fg-muted">=</span>
              <span className="select-none font-mono text-xs text-fg-muted">••••••••</span>
              <Button
                type="button"
                variant="ghost"
                className="ml-auto text-xs text-danger"
                disabled={patchMut.isPending}
                onClick={() => patchMut.mutate({ unset: [key] })}
              >
                remove
              </Button>
            </li>
          ))}
        </ul>
      )}
      {!envQuery.isLoading && keys.length === 0 && (
        <p className="text-xs text-fg-muted">No variables set.</p>
      )}
      <div className="flex items-end gap-2">
        <div className="flex-1">
          <FormField label="Name">
            <FormInput
              mono
              placeholder="MY_API_KEY"
              value={newKey}
              onChange={(e) => setNewKey(e.target.value)}
            />
          </FormField>
        </div>
        <div className="flex-1">
          <FormField label="Value">
            <FormInput
              mono
              type="password"
              autoComplete="off"
              placeholder="value"
              value={newValue}
              onChange={(e) => setNewValue(e.target.value)}
            />
          </FormField>
        </div>
        <Button
          type="button"
          variant="primary"
          disabled={!canAdd}
          pending={patchMut.isPending && !!patchMut.variables?.set}
          idleLabel={overwriting ? "overwrite" : "add"}
          pendingLabel="saving…"
          onClick={() => {
            if (!canAdd) return;
            patchMut.mutate({ set: { [trimmedKey]: newValue } });
          }}
        />
      </div>
      {overwriting && (
        <span className="text-xs text-warning">
          {trimmedKey} already exists. Saving replaces its value.
        </span>
      )}
    </div>
  );
}

function BoardDirectorEditor({ boardId, active }: { boardId: number; active: boolean }) {
  const qc = useQueryClient();
  const { push } = useToast();
  const statusQ = useQuery({
    queryKey: queryKeys.director(boardId),
    queryFn: () => api.director(boardId),
    enabled: active,
  });
  const limits = statusQ.data?.limits;
  const [maxSessions, setMaxSessions] = useState<number>(2);
  const [maxJobsPerHour, setMaxJobsPerHour] = useState<number>(6);
  const [autocompactTokens, setAutocompactTokens] = useState<number>(200000);

  useEffect(() => {
    if (limits) {
      setMaxSessions(limits.max_sessions ?? 2);
      setMaxJobsPerHour(limits.max_jobs_per_hour ?? 6);
      setAutocompactTokens(limits.autocompact_tokens ?? 200000);
    }
  }, [limits]);

  const saveMut = useMutation({
    mutationFn: () =>
      api.setDirectorLimits(boardId, {
        max_sessions: maxSessions,
        max_jobs_per_hour: maxJobsPerHour,
        autocompact_tokens: autocompactTokens,
      }),
    onSuccess: (s) => {
      qc.setQueryData(queryKeys.director(boardId), s);
      push("success", "Director settings saved to .board/board.json.");
    },
    onError: (e) => push("error", String(e)),
  });

  const dirty =
    !!limits &&
    (maxSessions !== (limits.max_sessions ?? 2) ||
      maxJobsPerHour !== (limits.max_jobs_per_hour ?? 6) ||
      autocompactTokens !== (limits.autocompact_tokens ?? 200000));

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-1.5">
        <span className="text-xs font-medium text-fg">Director harness</span>
        <DirectorAgentSwitch boardId={boardId} />
        <span className="text-xs text-fg-muted">
          Any harness picks up where another left off: the board, roadmap and brief are files.
        </span>
      </div>

      {limits ? (
        <>
          <div className="grid gap-1.5">
            <div className="flex items-baseline justify-between">
              <label htmlFor="board-dir-sessions" className="text-xs text-fg">
                Max worker sessions
              </label>
              <span className="font-mono text-xs text-fg-muted">{maxSessions}</span>
            </div>
            <input
              id="board-dir-sessions"
              type="range"
              min={1}
              max={6}
              value={Math.min(6, Math.max(1, maxSessions))}
              onChange={(e) => setMaxSessions(Number(e.target.value))}
              className="w-full"
            />
          </div>

          <div className="grid gap-1.5">
            <div className="flex items-baseline justify-between">
              <label htmlFor="board-dir-jobs" className="text-xs text-fg">
                Max jobs per hour
              </label>
              <span className="font-mono text-xs text-fg-muted">{maxJobsPerHour}</span>
            </div>
            <input
              id="board-dir-jobs"
              type="range"
              min={1}
              max={20}
              value={Math.min(20, Math.max(1, maxJobsPerHour))}
              onChange={(e) => setMaxJobsPerHour(Number(e.target.value))}
              className="w-full"
            />
          </div>

          <FormField label="Context limit (auto-compact tokens)">
            <FormInput
              mono
              type="number"
              min={100000}
              step={25000}
              value={String(autocompactTokens)}
              onChange={(e) => setAutocompactTokens(Math.max(100000, Number(e.target.value)))}
            />
            <span className="text-xs text-fg-muted">
              Claude Code uses native --autocompact; Antigravity and OpenCode start a fresh
              conversation with a transcript handover at the next start/resume once the estimated
              size reaches this limit. Mid-session growth is not polled. Saved to{" "}
              <span className="font-mono">.board/board.json</span>.
            </span>
          </FormField>

          <div className="mt-auto flex justify-end">
            <Button
              type="button"
              variant="primary"
              size="lg"
              disabled={!dirty || saveMut.isPending}
              pending={saveMut.isPending}
              idleLabel="Save changes"
              pendingLabel="Saving…"
              onClick={() => saveMut.mutate()}
            />
          </div>
        </>
      ) : (
        <p className="text-xs text-fg-muted">
          {statusQ.isLoading
            ? "Loading director settings…"
            : "No .board/board.json found for this board."}
        </p>
      )}
    </div>
  );
}

export function BoardSettings({
  open,
  board,
  onClose,
  onDeleted,
}: {
  open: boolean;
  board: Board;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const qc = useQueryClient();
  const { push } = useToast();
  const [tab, setTab] = useState<BoardSettingsTab>("general");
  const { fields, update, reset, hasRepo, hasMount } = useBoardForm(fieldsFromBoard(board));
  const [confirmDelete, setConfirmDelete] = useState(false);

  // Listing individual fields keeps the reset confined to the props this form
  // mirrors; depending on `board` would re-fire on every unrelated mutation
  // (timestamps, column counts, etc.) and stomp in-progress edits.
  useEffect(() => {
    reset(fieldsFromBoard(board));
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [
    reset,
    board.id,
    board.name,
    board.repo_path,
    board.mount_path,
    board.project_dir,
    board.worktree_root,
    board.base_branch,
    board.branch_prefix,
    board.git_author_name,
    board.git_author_email,
  ]);

  useEffect(() => {
    if (open) setTab("general");
  }, [open]);

  const updateMut = useMutation({
    mutationFn: () =>
      api.updateBoard(board.id, {
        name: fields.name.trim(),
        repo_path: fields.repo.trim(),
        mount_path: fields.mount.trim(),
        project_dir: fields.projectDir.trim(),
        worktree_root: fields.worktreeRoot.trim(),
        base_branch: fields.base.trim(),
        branch_prefix: fields.branchPrefix.trim(),
        git_author_name: fields.gitAuthorName.trim(),
        git_author_email: fields.gitAuthorEmail.trim(),
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.boards });
      qc.invalidateQueries({ queryKey: queryKeys.board(board.id) });
      push("success", "Board updated.");
      onClose();
    },
  });

  const deleteMut = useMutation({
    mutationFn: () => api.deleteBoard(board.id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.boards });
      push("success", `Deleted board "${board.name}".`);
      onDeleted();
    },
  });

  const dirty =
    fields.name.trim() !== board.name ||
    fields.repo.trim() !== board.repo_path ||
    fields.mount.trim() !== board.mount_path ||
    fields.projectDir.trim() !== board.project_dir ||
    fields.worktreeRoot.trim() !== board.worktree_root ||
    fields.base.trim() !== board.base_branch ||
    fields.branchPrefix.trim() !== board.branch_prefix ||
    fields.gitAuthorName.trim() !== board.git_author_name ||
    fields.gitAuthorEmail.trim() !== board.git_author_email;
  const valid =
    fields.name.trim() !== "" &&
    (hasRepo || hasMount) &&
    (!hasRepo || fields.base.trim() !== "") &&
    (!hasRepo || fields.worktreeRoot.trim() !== "");
  const worktreeRootChanged = fields.worktreeRoot.trim() !== board.worktree_root;
  const projectDirChanged = fields.projectDir.trim() !== board.project_dir;
  const busy = updateMut.isPending || deleteMut.isPending;

  return (
    <Modal open={open} onClose={onClose} title="Board settings" busy={busy}>
      <div className="flex flex-nowrap gap-x-4 overflow-x-auto border-b border-border px-6 text-sm [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
        <Tab active={tab === "general"} onClick={() => setTab("general")} label="general" />
        <Tab active={tab === "director"} onClick={() => setTab("director")} label="director" />
        <Tab active={tab === "git"} onClick={() => setTab("git")} label="git" />
        <Tab active={tab === "env"} onClick={() => setTab("env")} label="env" />
        <Tab active={tab === "danger"} onClick={() => setTab("danger")} label="danger" />
      </div>
      <form
        className="flex min-h-[420px] flex-col gap-3 p-4 text-sm"
        onSubmit={(e) => {
          e.preventDefault();
          if (tab === "env" || tab === "director") return; // saved per-tab
          if (!dirty || !valid) return;
          updateMut.mutate();
        }}
      >
        {tab === "general" && (
          <>
            <FormField label="Name">
              <FormInput
                value={fields.name}
                onChange={(e) => update("name", e.target.value)}
                required
              />
            </FormField>
            <FormField label="Mount path">
              <FormInput
                mono
                placeholder="host directory mounted into the container (defaults to repository)"
                value={fields.mount}
                onChange={(e) => update("mount", e.target.value)}
              />
            </FormField>
            <div className="flex flex-col gap-1 text-xs text-fg-muted">
              <span>
                slug: <span className="font-mono">{board.slug}</span>
              </span>
            </div>
          </>
        )}
        {tab === "git" && (
          <>
            <FormField label="Repository path">
              <FormInput
                mono
                placeholder="/host/path/to/repo (optional)"
                value={fields.repo}
                onChange={(e) => update("repo", e.target.value)}
              />
            </FormField>
            {hasRepo && (
              <FormField label="Project directory">
                <FormInput
                  mono
                  placeholder="subdirectory the agent works from, e.g. services/api (optional)"
                  value={fields.projectDir}
                  onChange={(e) => update("projectDir", e.target.value)}
                />
                {projectDirChanged && (
                  <span className="text-xs text-warning">
                    Running sessions keep the working directory their container was created with.
                    Restart a session to move it.
                  </span>
                )}
              </FormField>
            )}
            {hasRepo && (
              <FormField label="Base branch">
                <FormInput
                  value={fields.base}
                  onChange={(e) => update("base", e.target.value)}
                  required
                />
              </FormField>
            )}
            {hasRepo && (
              <FormField label="Worktree root">
                <FormInput
                  mono
                  placeholder="parent directory for this board's worktrees"
                  value={fields.worktreeRoot}
                  onChange={(e) => update("worktreeRoot", e.target.value)}
                  required
                />
                {worktreeRootChanged && (
                  <span className="text-xs text-warning">
                    Existing sessions will keep their old worktree paths and won't be cleaned up
                    automatically when the board is deleted. Stop and destroy them first if you want
                    a clean switch.
                  </span>
                )}
              </FormField>
            )}
            {hasRepo && (
              <FormField label="Branch prefix">
                <FormInput
                  mono
                  placeholder={`kanban/${board.slug}`}
                  value={fields.branchPrefix}
                  onChange={(e) => update("branchPrefix", e.target.value)}
                />
                <span className="text-xs text-fg-muted">
                  New session branches are{" "}
                  <span className="font-mono">
                    {`${fields.branchPrefix.trim() || `kanban/${board.slug}`}/<ticket-slug>`}
                  </span>
                  . Existing sessions keep their original branch.
                </span>
              </FormField>
            )}
            {hasRepo && (
              <fieldset className="flex flex-col gap-2 rounded border border-border p-3">
                <legend className="px-1 text-xs text-fg-muted">Commit identity</legend>
                <FormField label="Author name">
                  <FormInput
                    placeholder="leave blank to use the kanban container's git config"
                    value={fields.gitAuthorName}
                    onChange={(e) => update("gitAuthorName", e.target.value)}
                  />
                </FormField>
                <FormField label="Author email">
                  <FormInput
                    mono
                    type="email"
                    placeholder="you@example.com"
                    value={fields.gitAuthorEmail}
                    onChange={(e) => update("gitAuthorEmail", e.target.value)}
                  />
                </FormField>
                <span className="text-xs text-fg-muted">
                  Used for merge/squash commits when finishing a session. Set both fields to
                  override; leave blank to fall back to whatever git can auto-detect inside the
                  kanban container.
                </span>
              </fieldset>
            )}
          </>
        )}
        {tab === "director" && (
          <BoardDirectorEditor boardId={board.id} active={open && tab === "director"} />
        )}
        {tab === "env" && <BoardEnvEditor boardId={board.id} active={open && tab === "env"} />}
        {tab === "danger" && (
          <div>
            <h3 className="text-xs font-semibold uppercase tracking-wide text-danger">
              Danger zone
            </h3>
            <p className="mt-1 text-xs text-fg-muted">
              Deletes this board, all its tickets, and stops/destroys every running session
              (containers, worktrees, and branches).
            </p>
            <Button
              type="button"
              variant="danger"
              size="lg"
              className="mt-2 text-xs"
              disabled={busy}
              onClick={() => setConfirmDelete(true)}
              pending={deleteMut.isPending}
              idleLabel="delete board"
              pendingLabel="deleting…"
            />
          </div>
        )}
        {tab !== "danger" && tab !== "env" && tab !== "director" && (
          <div className="mt-auto flex items-center justify-end gap-2">
            <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button
              type="submit"
              variant="primary"
              size="lg"
              disabled={!dirty || !valid || busy}
              pending={updateMut.isPending}
              idleLabel="Save changes"
              pendingLabel="Saving…"
            />
          </div>
        )}
      </form>
      <ConfirmModal
        open={confirmDelete}
        onClose={() => setConfirmDelete(false)}
        title="Permanently delete board?"
        description={
          <>
            Permanently delete board <span className="font-medium">"{board.name}"</span>?
          </>
        }
        consequence="This stops all containers, removes worktrees, deletes branches, and removes every ticket."
        onConfirm={() => deleteMut.mutate()}
        confirmLabel="delete board"
        confirmPendingLabel="deleting…"
        pending={deleteMut.isPending}
      />
    </Modal>
  );
}
