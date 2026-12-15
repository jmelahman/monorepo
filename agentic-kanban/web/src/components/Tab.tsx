export function Tab({
  active,
  onClick,
  label,
  className = "",
}: {
  active: boolean;
  onClick: () => void;
  label: string;
  className?: string;
}) {
  const hasTracking = /\btracking-/.test(className);
  const hasTextSize = /\btext-\[|\btext-(?:xs|sm|base|lg|xl)/.test(className);
  return (
    <button
      type="button"
      onClick={onClick}
      aria-current={active || undefined}
      className={`flex shrink-0 items-center whitespace-nowrap border-b-2 bg-transparent py-3.5 font-mono uppercase transition-colors duration-150 ${
        hasTextSize ? "" : "text-[12px]"
      } ${hasTracking ? "" : "tracking-[0.08em]"} ${
        active ? "border-accent-500 text-fg" : "border-transparent text-fg-muted hover:text-fg"
      } ${className}`}
    >
      {label}
    </button>
  );
}
