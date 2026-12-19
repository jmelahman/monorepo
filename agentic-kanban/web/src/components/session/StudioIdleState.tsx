import { Button } from "../Button";

export function StudioIdleState({
  title,
  description,
  showStart,
  onStart,
}: {
  title: string;
  description: string;
  showStart: boolean;
  onStart: () => void;
}) {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-2 px-6 text-center">
      <div className="font-mono text-[12px] font-medium uppercase tracking-[0.08em] text-fg">
        {title}
      </div>
      <p className="max-w-[52ch] font-mono text-[12px] text-fg-dim">{description}</p>
      {showStart && (
        <Button type="button" variant="primary" size="md" className="mt-1.5" onClick={onStart}>
          Start Session
        </Button>
      )}
    </div>
  );
}
