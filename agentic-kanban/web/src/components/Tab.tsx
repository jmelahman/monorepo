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
  return (
    <button
      type="button"
      onClick={onClick}
      aria-current={active || undefined}
      className={`flex items-center border-b-2 bg-transparent py-3.5 font-mono text-[12px] uppercase tracking-[0.08em] transition-colors duration-150 ${
        active ? "border-accent-500 text-fg" : "border-transparent text-fg-muted hover:text-fg"
      } ${className}`}
    >
      {label}
    </button>
  );
}
