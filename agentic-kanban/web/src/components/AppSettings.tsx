import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { api, type DirectorAgent } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { setDevToolbarPrefs, useDevToolbarPrefs } from "@/components/devToolbar/preferences";
import { ACCENTS, type Accent, setAccent, useAccent } from "@/hooks/useAccent";
import { type Contrast, setContrast, useContrast } from "@/hooks/useContrast";
import { useDevToolbarEnabled } from "@/hooks/useDevToolbarEnabled";
import { setThemeMode, type ThemeMode, useThemeMode } from "@/hooks/useThemeMode";
import {
  setTerminalOrientation,
  type TerminalOrientation,
  useTerminalOrientation,
} from "@/hooks/useTerminalOrientation";
import { useToast } from "@/toast";
import { Button } from "./Button";
import { FormField, FormInput } from "./FormField";
import { KeybindingsSettings } from "./KeybindingsSettings";
import { Modal } from "./Modal";
import { NotificationSettings } from "./NotificationSettings";
import { Tab } from "./Tab";

const ACCENT_LABELS: Record<Accent, string> = {
  red: "Red",
  orange: "Orange",
  amber: "Amber",
  green: "Green",
  teal: "Teal",
  blue: "Blue",
  indigo: "Indigo",
  purple: "Purple",
  pink: "Pink",
};

type SettingsTab =
  "studio" | "general" | "appearance" | "notifications" | "shortcuts" | "developer";

export function AppSettings({
  open,
  onClose,
  directorBoardId,
}: {
  open: boolean;
  onClose: () => void;
  directorBoardId?: number | null;
}) {
  const qc = useQueryClient();
  const { push } = useToast();
  const hasDirector = directorBoardId != null && directorBoardId > 0;
  const directorQ = useQuery({
    queryKey: queryKeys.director(directorBoardId ?? 0),
    queryFn: () => api.director(directorBoardId!),
    enabled: open && hasDirector,
  });
  const settingsQ = useQuery({
    queryKey: queryKeys.settings,
    queryFn: api.getSettings,
    enabled: open,
  });
  const harnessesQ = useQuery({
    queryKey: queryKeys.harnesses,
    queryFn: api.listHarnesses,
    enabled: open,
  });
  const versionQ = useQuery({
    queryKey: queryKeys.version,
    queryFn: api.getVersion,
    staleTime: Infinity,
    enabled: open,
  });

  const [tab, setTab] = useState<SettingsTab>(hasDirector ? "studio" : "general");
  const [harness, setHarness] = useState<string>("");
  const [worktreesRoot, setWorktreesRoot] = useState<string>("");
  const [signCommits, setSignCommits] = useState<boolean>(false);
  const [maxSessions, setMaxSessions] = useState<number>(2);
  const [maxJobsPerHour, setMaxJobsPerHour] = useState<number>(6);
  const [autocompactTokens, setAutocompactTokens] = useState<number>(200000);
  const savedOrientation = useTerminalOrientation();
  const [orientation, setOrientation] = useState<TerminalOrientation>(savedOrientation);
  const { mode } = useThemeMode();
  const contrast = useContrast();
  const accent = useAccent();
  const devToolbarEnabled = useDevToolbarEnabled();
  const devToolbarPrefs = useDevToolbarPrefs();

  const agentMut = useMutation({
    mutationFn: (agent: DirectorAgent) => api.setDirectorAgent(directorBoardId!, agent),
    onSuccess: (s) => {
      if (directorBoardId) qc.setQueryData(queryKeys.director(directorBoardId), s);
    },
    onError: (e) => push("error", String(e)),
  });

  const powerMut = useMutation({
    mutationFn: (action: "start" | "pause") =>
      action === "start"
        ? api.startDirector(directorBoardId!)
        : api.stopDirector(directorBoardId!, true),
    onSuccess: (s) => {
      if (directorBoardId) qc.setQueryData(queryKeys.director(directorBoardId), s);
    },
    onError: (e) => push("error", String(e)),
  });

  useEffect(() => {
    if (settingsQ.data) {
      setHarness(settingsQ.data.harness);
      setWorktreesRoot(settingsQ.data.worktrees_root);
      setSignCommits(settingsQ.data.sign_commits);
    }
  }, [settingsQ.data]);

  useEffect(() => {
    if (directorQ.data?.limits) {
      setMaxSessions(directorQ.data.limits.max_sessions ?? 2);
      setMaxJobsPerHour(directorQ.data.limits.max_jobs_per_hour ?? 6);
      setAutocompactTokens(directorQ.data.limits.autocompact_tokens ?? 200000);
    }
  }, [directorQ.data?.limits]);

  // Re-sync the form to the persisted value each time the modal opens.
  // only `open` toggles re-sync; the saved value is read at that moment.
  useEffect(() => {
    if (open) {
      setOrientation(savedOrientation);
      setTab(hasDirector ? "studio" : "general");
    }
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [open, hasDirector]);

  const savedMaxSessions = directorQ.data?.limits?.max_sessions ?? 2;
  const savedMaxJobsPerHour = directorQ.data?.limits?.max_jobs_per_hour ?? 6;
  const savedAutocompactTokens = directorQ.data?.limits?.autocompact_tokens ?? 200000;
  const directorLimitsDirty =
    hasDirector &&
    !!directorQ.data?.limits &&
    (maxSessions !== savedMaxSessions ||
      maxJobsPerHour !== savedMaxJobsPerHour ||
      autocompactTokens !== savedAutocompactTokens);

  const updateMut = useMutation({
    mutationFn: async () => {
      if (orientation !== savedOrientation) setTerminalOrientation(orientation);
      if (directorLimitsDirty && directorBoardId) {
        const updated = await api.setDirectorLimits(directorBoardId, {
          max_sessions: maxSessions,
          max_jobs_per_hour: maxJobsPerHour,
          autocompact_tokens: autocompactTokens,
        });
        qc.setQueryData(queryKeys.director(directorBoardId), updated);
      }
      const payload: { harness?: string; worktrees_root?: string; sign_commits?: boolean } = {};
      if (settingsQ.data && harness !== settingsQ.data.harness) payload.harness = harness;
      if (
        settingsQ.data &&
        !settingsQ.data.worktrees_root_locked &&
        worktreesRoot.trim() !== settingsQ.data.worktrees_root
      ) {
        payload.worktrees_root = worktreesRoot.trim();
      }
      if (settingsQ.data && signCommits !== settingsQ.data.sign_commits) {
        payload.sign_commits = signCommits;
      }
      if (Object.keys(payload).length > 0) {
        await api.updateSettings(payload);
      }
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.settings });
      push("success", "Settings saved.");
      onClose();
    },
    onError: (e) => push("error", String(e)),
  });

  const harnessDirty = settingsQ.data ? harness !== settingsQ.data.harness : false;
  const worktreesRootDirty = settingsQ.data
    ? !settingsQ.data.worktrees_root_locked &&
      worktreesRoot.trim() !== settingsQ.data.worktrees_root
    : false;
  const orientationDirty = orientation !== savedOrientation;
  const signCommitsDirty = settingsQ.data ? signCommits !== settingsQ.data.sign_commits : false;
  const dirty =
    harnessDirty ||
    orientationDirty ||
    worktreesRootDirty ||
    signCommitsDirty ||
    directorLimitsDirty;
  const busy = updateMut.isPending;
  const harnesses = harnessesQ.data ?? [];
  const worktreesLocked = settingsQ.data?.worktrees_root_locked ?? false;
  const worktreesResolved = settingsQ.data?.worktrees_root_resolved ?? "";

  const director = directorQ.data;
  const directorAgent = agentMut.isPending ? agentMut.variables : (director?.agent ?? "claude");

  return (
    <Modal open={open} onClose={onClose} title="Settings" busy={busy}>
      <div className="flex flex-nowrap gap-x-2.5 overflow-x-auto border-b border-border px-6 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
        {hasDirector && (
          <Tab
            active={tab === "studio"}
            onClick={() => setTab("studio")}
            label="director"
            className="text-[10.5px] tracking-[0.04em]"
          />
        )}
        <Tab
          active={tab === "general"}
          onClick={() => setTab("general")}
          label="general"
          className="text-[10.5px] tracking-[0.04em]"
        />
        <Tab
          active={tab === "appearance"}
          onClick={() => setTab("appearance")}
          label="appearance"
          className="text-[10.5px] tracking-[0.04em]"
        />
        <Tab
          active={tab === "notifications"}
          onClick={() => setTab("notifications")}
          label="notifications"
          className="text-[10.5px] tracking-[0.04em]"
        />
        <Tab
          active={tab === "shortcuts"}
          onClick={() => setTab("shortcuts")}
          label="shortcuts"
          className="text-[10.5px] tracking-[0.04em]"
        />
        {devToolbarEnabled && (
          <Tab
            active={tab === "developer"}
            onClick={() => setTab("developer")}
            label="developer"
            className="text-[10.5px] tracking-[0.04em]"
          />
        )}
      </div>
      <form
        className="flex min-h-[420px] flex-col gap-5 p-6 text-sm"
        onSubmit={(e) => {
          e.preventDefault();
          if (!dirty) return;
          updateMut.mutate();
        }}
      >
        {tab === "studio" && hasDirector && (
          <>
            <div>
              <div className="mb-2 text-fg">Director runs on</div>
              <div className="flex gap-2">
                <Button
                  type="button"
                  variant={directorAgent === "claude" ? "primary" : "neutral"}
                  disabled={!director || agentMut.isPending}
                  onClick={() => agentMut.mutate("claude")}
                >
                  Claude Code
                </Button>
                <Button
                  type="button"
                  variant={directorAgent === "agy" ? "primary" : "neutral"}
                  disabled={!director || agentMut.isPending}
                  onClick={() => agentMut.mutate("agy")}
                >
                  Antigravity
                </Button>
              </div>
              <div className="mt-1.5 text-[13px] text-fg-muted">
                Either picks up where the other left off: the board, roadmap and brief are files.
              </div>
            </div>

            <div>
              <div className="mb-2 text-fg">Workers run on</div>
              <div className="flex flex-wrap gap-2">
                <Button
                  type="button"
                  variant={harness === "" ? "primary" : "neutral"}
                  onClick={() => setHarness("")}
                >
                  Director picks
                </Button>
                {harnesses.map((h) => (
                  <Button
                    key={h.id}
                    type="button"
                    variant={harness === h.id ? "primary" : "neutral"}
                    onClick={() => setHarness(h.id)}
                  >
                    {h.label}
                  </Button>
                ))}
              </div>
            </div>

            <div className="flex items-center">
              <div className="flex-1">
                <div className="text-fg">Brief</div>
                <div className="font-mono text-[12px] text-fg-muted">
                  .board/director.md{director && !director.brief ? " (not created yet)" : ""}
                </div>
              </div>
            </div>

            {director?.limits && (
              <>
                <div className="grid gap-1.5">
                  <div className="flex items-baseline justify-between">
                    <label htmlFor="director-max-sessions">Workers at once</label>
                    <span className="font-mono text-xs text-fg-muted">
                      {director.workers?.length ?? 0} / {maxSessions}
                    </span>
                  </div>
                  <input
                    id="director-max-sessions"
                    type="range"
                    min={1}
                    max={6}
                    value={Math.min(6, Math.max(1, maxSessions))}
                    onChange={(e) => setMaxSessions(Number(e.target.value))}
                    aria-label="Workers at once"
                    className="w-full"
                  />
                </div>
                <div className="grid gap-1.5">
                  <div className="flex items-baseline justify-between">
                    <label htmlFor="director-max-jobs">Jobs per hour</label>
                    <span className="font-mono text-xs text-fg-muted">{maxJobsPerHour}</span>
                  </div>
                  <input
                    id="director-max-jobs"
                    type="range"
                    min={1}
                    max={20}
                    value={Math.min(20, Math.max(1, maxJobsPerHour))}
                    onChange={(e) => setMaxJobsPerHour(Number(e.target.value))}
                    aria-label="Jobs per hour"
                    className="w-full"
                  />
                </div>
                <div className="grid gap-1.5">
                  <div className="flex items-baseline justify-between">
                    <label htmlFor="director-autocompact">Context limit (auto-compact)</label>
                    <span className="font-mono text-xs text-fg-muted">
                      {Math.round(autocompactTokens / 1000)}k tokens
                    </span>
                  </div>
                  <input
                    id="director-autocompact"
                    type="number"
                    min={100000}
                    step={25000}
                    value={autocompactTokens}
                    onChange={(e) => setAutocompactTokens(Math.max(100000, Number(e.target.value)))}
                    aria-label="Context limit (auto-compact tokens)"
                    className="border border-border-strong bg-surface px-2 py-1 font-mono text-xs text-fg outline-none focus:border-accent-500"
                  />
                  <div className="text-[12px] text-fg-muted">
                    Claude Code only. Antigravity has no auto-compact limit. Saved to{" "}
                    <span className="font-mono">.board/board.json</span>; takes effect on next
                    director start.
                  </div>
                </div>
              </>
            )}

            <div className="flex items-center gap-2 border-t border-border pt-4">
              <div className="flex-1">
                <div className="text-fg">Director</div>
                <div className="text-[13px] text-fg-muted">
                  {director?.running
                    ? "Running. Pausing stops new work; workers finish theirs."
                    : director?.paused
                      ? "Paused. Resume to let the director start new work."
                      : "Stopped. Start to watch the board."}
                </div>
              </div>
              {director?.running ? (
                <Button
                  type="button"
                  variant="neutral"
                  disabled={powerMut.isPending}
                  onClick={() => powerMut.mutate("pause")}
                >
                  Pause
                </Button>
              ) : (
                <Button
                  type="button"
                  variant="primary"
                  disabled={!director || powerMut.isPending}
                  onClick={() => powerMut.mutate("start")}
                >
                  {director?.paused ? "Resume" : "Start"}
                </Button>
              )}
            </div>
          </>
        )}
        {tab === "general" && (
          <>
            <FormField label="Agent harness">
              <select
                className="rounded bg-surface px-2 py-1"
                value={harness}
                onChange={(e) => setHarness(e.target.value)}
                disabled={settingsQ.isLoading || harnessesQ.isLoading}
              >
                <option value="">Use project or default</option>
                {harnesses.map((h) => (
                  <option key={h.id} value={h.id}>
                    {h.label}
                  </option>
                ))}
              </select>
              <span className="text-xs text-fg-muted">
                Saved to <span className="font-mono">~/.config/kanban/config.toml</span>. Takes
                effect on the next session attach; running terminals keep their current process.
                Leave unset to fall back to the repo's project config (
                <span className="font-mono">.kanban.toml</span> or{" "}
                <span className="font-mono">.config/kanban/config.toml</span>) or the default.
              </span>
            </FormField>
            <FormField label="Worktrees directory">
              <FormInput
                mono
                type="text"
                className="disabled:opacity-50"
                value={worktreesRoot}
                placeholder={worktreesResolved || "~/.local/share/kanban/worktrees"}
                onChange={(e) => setWorktreesRoot(e.target.value)}
                disabled={settingsQ.isLoading || worktreesLocked}
                spellCheck={false}
              />
              <span className="text-xs text-fg-muted">
                Parent directory for new boards' worktrees. Leave empty to use the default. Supports{" "}
                <span className="font-mono">~</span> for your home directory. Existing boards keep
                their stored <span className="font-mono">worktree_root</span>.
                {worktreesLocked && (
                  <>
                    {" "}
                    Currently locked by <span className="font-mono">--worktrees-dir</span> or{" "}
                    <span className="font-mono">$KANBAN_WORKTREES_DIR</span>:{" "}
                    <span className="font-mono">{worktreesResolved}</span>.
                  </>
                )}
              </span>
            </FormField>
            <FormField label="Terminal position">
              <select
                className="rounded bg-surface px-2 py-1"
                value={orientation}
                onChange={(e) => setOrientation(e.target.value as TerminalOrientation)}
              >
                <option value="vertical">right</option>
                <option value="horizontal">bottom</option>
              </select>
            </FormField>
            <FormField label="Sign commits">
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={signCommits}
                  onChange={(e) => setSignCommits(e.target.checked)}
                  disabled={settingsQ.isLoading}
                />
                <span>Sign kanban's merge &amp; squash commits</span>
              </label>
              <span className="text-xs text-fg-muted">
                Off by default: kanban forces signing off so merges don't fail when the container
                has no key. When on, it defers to your gitconfig's{" "}
                <span className="font-mono">commit.gpgsign</span>, so mount your signing key and
                agent into the container. Saved to{" "}
                <span className="font-mono">~/.config/kanban/config.toml</span>.
              </span>
            </FormField>
          </>
        )}
        {tab === "appearance" && (
          <fieldset className="flex flex-col gap-2">
            <div className="flex flex-col gap-1">
              <span className="text-xs text-fg-muted">Theme</span>
              <ThemeModeToggle value={mode} onChange={setThemeMode} />
            </div>
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={contrast === "high"}
                onChange={(e) => setContrast(e.target.checked ? "high" : ("normal" as Contrast))}
              />
              <span>High contrast</span>
            </label>
            <div className="flex flex-col gap-1">
              <span className="text-xs text-fg-muted">Accent</span>
              <AccentSwatches value={accent} onChange={setAccent} />
            </div>
          </fieldset>
        )}
        {tab === "notifications" && <NotificationSettings />}
        {tab === "shortcuts" && <KeybindingsSettings />}
        {tab === "developer" && devToolbarEnabled && (
          <fieldset className="flex flex-col gap-2">
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={devToolbarPrefs.open}
                onChange={(e) => setDevToolbarPrefs({ ...devToolbarPrefs, open: e.target.checked })}
              />
              <span>Show developer toolbar</span>
            </label>
            <span className="text-xs text-fg-muted">
              Floating overlay of live frontend health metrics: FPS, JS heap, DOM / React Query
              activity, and SSE status. Use the toolbar's own controls to reposition it or choose
              which sections show.
            </span>
          </fieldset>
        )}
        <div className="mt-auto flex items-center justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button
            type="submit"
            variant="primary"
            size="lg"
            disabled={!dirty || busy}
            pending={updateMut.isPending}
            idleLabel="Save changes"
            pendingLabel="Saving…"
          />
        </div>
      </form>
      <footer className="border-t border-border px-4 py-2 font-mono text-[11px] text-fg-muted">
        {versionQ.data?.version ?? "…"}
      </footer>
    </Modal>
  );
}

function ThemeModeToggle({
  value,
  onChange,
}: {
  value: ThemeMode;
  onChange: (v: ThemeMode) => void;
}) {
  const opts: { v: ThemeMode; label: string }[] = [
    { v: "system", label: "System" },
    { v: "light", label: "Light" },
    { v: "dark", label: "Dark" },
  ];
  const activeIndex = Math.max(
    0,
    opts.findIndex((o) => o.v === value),
  );
  const refs = useRef<(HTMLButtonElement | null)[]>([]);
  const onKeyDown = (e: React.KeyboardEvent<HTMLButtonElement>) => {
    let next = activeIndex;
    if (e.key === "ArrowRight" || e.key === "ArrowDown") {
      next = (activeIndex + 1) % opts.length;
    } else if (e.key === "ArrowLeft" || e.key === "ArrowUp") {
      next = (activeIndex - 1 + opts.length) % opts.length;
    } else if (e.key === "Home") {
      next = 0;
    } else if (e.key === "End") {
      next = opts.length - 1;
    } else {
      return;
    }
    e.preventDefault();
    onChange(opts[next].v);
    refs.current[next]?.focus();
  };
  return (
    <div
      role="radiogroup"
      className="inline-flex w-fit overflow-hidden rounded border border-border"
    >
      {opts.map((o, i) => {
        const active = o.v === value;
        return (
          // custom-styled radio toggle; <input type="radio"> can't carry the same visual treatment.
          <button
            key={o.v}
            ref={(el) => {
              refs.current[i] = el;
            }}
            type="button"
            role="radio"
            aria-checked={active}
            tabIndex={active ? 0 : -1}
            onClick={() => onChange(o.v)}
            onKeyDown={onKeyDown}
            className={`px-3 py-1 text-sm transition-colors duration-150 ${
              i > 0 ? "border-l border-border" : ""
            } ${active ? "bg-accent-700 text-white" : "bg-surface text-fg hover:bg-surface-2"}`}
          >
            {o.label}
          </button>
        );
      })}
    </div>
  );
}

function AccentSwatches({ value, onChange }: { value: Accent; onChange: (v: Accent) => void }) {
  return (
    <div className="flex flex-wrap gap-2">
      {ACCENTS.map((a) => {
        const active = a === value;
        return (
          <button
            key={a}
            type="button"
            data-accent-swatch={a}
            aria-label={ACCENT_LABELS[a]}
            aria-pressed={active}
            title={ACCENT_LABELS[a]}
            onClick={() => onChange(a)}
            data-accent={a}
            className={`h-7 w-7 rounded-full border border-border transition-transform duration-150 hover:scale-110 ${
              active ? "ring-2 ring-fg ring-offset-2 ring-offset-surface" : ""
            }`}
            style={{ backgroundColor: "var(--color-accent-700)" }}
          />
        );
      })}
    </div>
  );
}
