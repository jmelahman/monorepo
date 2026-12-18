import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import {
  api,
  type DirectorAgent,
  type DirectorSettingsPatch,
  type DirectorStatus,
} from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useCopyFeedback } from "@/hooks/useCopyFeedback";
import { useToast } from "@/toast";
import { Button } from "../Button";
import { BriefEditor } from "./BriefEditor";
import {
  attachCommand,
  DIRECTOR_PERMISSIONS,
  JOBS_MAX,
  mayAct,
  pauseEverythingButton,
  pauseEverythingText,
  withPermission,
  WORKERS_MAX,
} from "./directorPrefs";

const DRIVERS: { id: DirectorAgent; label: string }[] = [
  { id: "claude", label: "Claude Code" },
  { id: "agy", label: "Antigravity" },
  { id: "opencode", label: "OpenCode" },
  { id: "codex", label: "Codex" },
];

// DirectorSettings is Settings → Director, native's director_prefs.rs. Every
// control writes through the server to the board's .board/board.json (or
// .board/director.md for the brief) as soon as it changes, and the section
// redraws from the status the server answers with.
export function DirectorSettings({
  boardId,
  onBriefOpenChange,
}: {
  boardId: number;
  onBriefOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const { push } = useToast();
  const directorQ = useQuery({
    queryKey: queryKeys.director(boardId),
    queryFn: () => api.director(boardId),
  });
  const harnessesQ = useQuery({ queryKey: queryKeys.harnesses, queryFn: api.listHarnesses });
  const director = directorQ.data;
  const limits = director?.limits ?? {};
  const connected = !!director;

  const onStatus = (s: DirectorStatus) => qc.setQueryData(queryKeys.director(boardId), s);
  const onError = (e: unknown) => push("error", String(e));

  const agentMut = useMutation({
    mutationFn: (agent: DirectorAgent) => api.setDirectorAgent(boardId, agent),
    onSuccess: onStatus,
    onError,
  });
  // pending shows a change as made from the click that makes it, not a
  // render later, so a checkbox never flicks back while the write is out.
  const [pending, setPending] = useState<DirectorSettingsPatch | null>(null);
  const limitsMut = useMutation({
    mutationFn: (patch: DirectorSettingsPatch) => api.setDirectorLimits(boardId, patch),
    onSuccess: onStatus,
    onError: (e) => {
      onError(e);
      void qc.invalidateQueries({ queryKey: queryKeys.director(boardId) });
    },
    onSettled: () => setPending(null),
  });
  const setLimits = (patch: DirectorSettingsPatch) => {
    setPending(patch);
    limitsMut.mutate(patch);
  };
  const pauseQ = useQuery({
    queryKey: queryKeys.pause,
    queryFn: api.pauseState,
  });
  const pauseMut = useMutation({
    mutationFn: (paused: boolean) => api.setPaused(paused),
    onSuccess: (s) => {
      qc.setQueryData(queryKeys.pause, s);
      void qc.invalidateQueries({ queryKey: queryKeys.director(boardId) });
    },
    onError,
  });

  const [briefOpen, setBriefOpen] = useState(false);
  const openBrief = (open: boolean) => {
    setBriefOpen(open);
    onBriefOpenChange(open);
  };

  const { copied, markCopied } = useCopyFeedback();
  const attach = attachCommand(boardId);

  const agent = agentMut.isPending ? agentMut.variables : director?.agent;
  const workerHarness = pending?.worker_harness ?? limits.worker_harness ?? "";
  const forbid = pending?.forbid ?? limits.forbid;
  const operator = (pending?.mode ?? limits.mode) === "operator";
  const workerChoices = [
    { id: "", label: "Director picks" },
    ...(harnessesQ.data ?? []).map((h) => ({ id: h.id, label: h.label })),
  ];
  const pauseButton = pauseEverythingButton(pauseQ.data);
  const paused = pauseQ.data?.paused ?? false;

  return (
    <div className="flex flex-col gap-5" data-settings-section="director">
      <Group title="Director runs on">
        <div className="flex flex-wrap gap-2">
          {DRIVERS.map((d) => (
            <Choice
              key={d.id}
              chosen={agent === d.id}
              disabled={!connected || agentMut.isPending}
              onClick={() => agentMut.mutate(d.id)}
            >
              {d.label}
            </Choice>
          ))}
        </div>
        <Note>
          Any of them picks up where another left off: the board, roadmap and brief are files.
        </Note>
      </Group>

      <Group title="Workers run on">
        <div className="flex flex-wrap gap-2">
          {workerChoices.map((c) => (
            <Choice
              key={c.id || "director"}
              chosen={connected && workerHarness === c.id}
              disabled={!connected || limitsMut.isPending}
              onClick={() => setLimits({ worker_harness: c.id })}
            >
              {c.label}
            </Choice>
          ))}
        </div>
      </Group>

      <fieldset className="flex flex-col gap-2">
        <legend className="mb-2 text-fg">The director may</legend>
        <div className="grid grid-cols-1 gap-x-4 gap-y-2 sm:grid-cols-2">
          {DIRECTOR_PERMISSIONS.map((p) => (
            <Check
              key={p.act}
              label={p.label}
              checked={mayAct(forbid, p.act)}
              disabled={!connected || limitsMut.isPending}
              onChange={(on) => setLimits({ forbid: withPermission(forbid, p.act, on) })}
            />
          ))}
          <Check
            label="Run the board on its own"
            title="Operator mode: it fills worker slots from Ready without waiting to be asked. Applies when it next starts."
            checked={operator}
            disabled={!connected || limitsMut.isPending}
            onChange={(on) => setLimits({ mode: on ? "operator" : "interactive" })}
          />
        </div>
      </fieldset>

      <Row
        title="Brief"
        sub={
          <span className="font-mono text-[12px]">
            .board/director.md{connected && !director.brief ? " · not written yet" : ""}
          </span>
        }
      >
        <Button
          type="button"
          variant="neutral"
          disabled={!connected}
          onClick={() => openBrief(true)}
        >
          {connected && !director.brief ? "Write" : "Edit"}
        </Button>
      </Row>

      <LimitSlider
        id="director-max-sessions"
        label="Workers at once"
        max={WORKERS_MAX}
        saved={limits.max_sessions}
        disabled={!connected}
        onCommit={(v) => setLimits({ max_sessions: v })}
        show={(v) => `${director?.workers?.length ?? 0} / ${v}`}
      />
      <LimitSlider
        id="director-max-jobs"
        label="Jobs per hour"
        max={JOBS_MAX}
        saved={limits.max_jobs_per_hour}
        disabled={!connected}
        onCommit={(v) => setLimits({ max_jobs_per_hour: v })}
      />
      <AutocompactField
        saved={limits.autocompact_tokens}
        disabled={!connected}
        onCommit={(v) => setLimits({ autocompact_tokens: v })}
      />

      <Row title="Pause everything" sub={pauseEverythingText(pauseQ.data)}>
        {pauseButton && (
          <Button
            type="button"
            variant={paused ? "primary" : "neutral"}
            disabled={pauseMut.isPending}
            onClick={() => pauseMut.mutate(!paused)}
          >
            {pauseButton}
          </Button>
        )}
      </Row>

      <Row
        title="Attach from a shell"
        sub={
          <code className="font-mono text-[12px] break-all text-fg-soft" data-attach-command>
            {attach}
          </code>
        }
      >
        <Button
          type="button"
          variant="neutral"
          onClick={() => {
            void navigator.clipboard?.writeText(attach).then(markCopied, () => {});
          }}
        >
          {copied ? "Copied" : "Copy"}
        </Button>
      </Row>

      <BriefEditor boardId={boardId} open={briefOpen} onClose={() => openBrief(false)} />
    </div>
  );
}

function Group({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div>
      <div className="mb-2 text-fg">{title}</div>
      {children}
    </div>
  );
}

function Note({ children }: { children: React.ReactNode }) {
  return <div className="mt-1.5 text-[13px] text-fg-muted">{children}</div>;
}

function Row({
  title,
  sub,
  children,
}: {
  title: string;
  sub: React.ReactNode;
  children?: React.ReactNode;
}) {
  return (
    <div className="flex items-center gap-3">
      <div className="min-w-0 flex-1">
        <div className="text-fg">{title}</div>
        <div className="text-[13px] text-fg-muted">{sub}</div>
      </div>
      {children}
    </div>
  );
}

function Choice({
  chosen,
  disabled,
  onClick,
  children,
}: {
  chosen: boolean;
  disabled: boolean;
  onClick: () => void;
  children: React.ReactNode;
}) {
  return (
    <Button
      type="button"
      variant={chosen ? "primary" : "neutral"}
      aria-pressed={chosen}
      disabled={disabled}
      onClick={onClick}
    >
      {children}
    </Button>
  );
}

function Check({
  label,
  title,
  checked,
  disabled,
  onChange,
}: {
  label: string;
  title?: string;
  checked: boolean;
  disabled: boolean;
  onChange: (on: boolean) => void;
}) {
  return (
    <label className="flex items-center gap-2" title={title}>
      <input
        type="checkbox"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span>{label}</span>
    </label>
  );
}

// LimitSlider saves its value once the user stops dragging for a moment, as
// native's sliders do, so one drag is one write.
function LimitSlider({
  id,
  label,
  max,
  saved,
  disabled,
  onCommit,
  show = String,
}: {
  id: string;
  label: string;
  max: number;
  saved: number | undefined;
  disabled: boolean;
  onCommit: (v: number) => void;
  show?: (v: number) => string;
}) {
  const [value, setValue] = useState<number | null>(null);
  const timer = useRef<number | null>(null);
  useEffect(
    () => () => {
      if (timer.current != null) clearTimeout(timer.current);
    },
    [],
  );
  const shown = Math.min(max, Math.max(1, value ?? saved ?? 1));
  return (
    <div className="grid gap-1.5">
      <div className="flex items-baseline justify-between">
        <label htmlFor={id}>{label}</label>
        <span className="font-mono text-xs text-fg-muted">{show(shown)}</span>
      </div>
      <input
        id={id}
        type="range"
        min={1}
        max={max}
        value={shown}
        disabled={disabled}
        onChange={(e) => {
          const v = Number(e.target.value);
          setValue(v);
          if (timer.current != null) clearTimeout(timer.current);
          timer.current = window.setTimeout(() => {
            timer.current = null;
            setValue(null);
            if (v !== saved) onCommit(v);
          }, 400);
        }}
        className="w-full"
      />
    </div>
  );
}

const AUTOCOMPACT_MIN = 100000;
const AUTOCOMPACT_DEFAULT = 200000;

function AutocompactField({
  saved,
  disabled,
  onCommit,
}: {
  saved: number | undefined;
  disabled: boolean;
  onCommit: (v: number) => void;
}) {
  const current = saved || AUTOCOMPACT_DEFAULT;
  const [draft, setDraft] = useState<string | null>(null);
  const commit = () => {
    if (draft == null) return;
    const v = Math.max(AUTOCOMPACT_MIN, Number(draft) || AUTOCOMPACT_MIN);
    setDraft(null);
    if (v !== current) onCommit(v);
  };
  const shown = draft ?? String(current);
  return (
    <div className="grid gap-1.5">
      <div className="flex items-baseline justify-between">
        <label htmlFor="director-autocompact">Context limit (auto-compact)</label>
        <span className="font-mono text-xs text-fg-muted">
          {Math.round((Number(shown) || 0) / 1000)}k tokens
        </span>
      </div>
      <input
        id="director-autocompact"
        type="number"
        min={AUTOCOMPACT_MIN}
        step={25000}
        value={shown}
        disabled={disabled}
        onChange={(e) => setDraft(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            commit();
          }
        }}
        className="border border-border-strong bg-surface px-2 py-1 font-mono text-xs text-fg outline-none focus:border-accent-500"
      />
      <div className="text-[12px] text-fg-muted">
        Claude Code uses native --autocompact. Antigravity, Codex and OpenCode start a fresh
        conversation with a transcript handover at the next start/resume once the estimated size
        reaches this limit; mid-session growth is not polled.
      </div>
    </div>
  );
}
