import type { ButtonHTMLAttributes, ReactNode } from "react";

type Variant = "primary" | "secondary" | "neutral" | "danger" | "ghost" | "dashed";
type Size = "sm" | "md" | "lg" | "icon";

type Props = Omit<ButtonHTMLAttributes<HTMLButtonElement>, "children"> & {
  variant?: Variant;
  size?: Size;
  pending?: boolean;
  idleLabel?: ReactNode;
  pendingLabel?: ReactNode;
  children?: ReactNode;
};

const BASE =
  "border transition-[color,background-color,border-color,transform] duration-150 ease-(--ease-out) enabled:active:scale-[0.97] motion-reduce:enabled:active:scale-100 disabled:opacity-50 disabled:cursor-not-allowed";

const VARIANTS: Record<Variant, string> = {
  primary:
    "bg-primary-bg border-primary-bg text-primary-fg font-medium enabled:hover:bg-primary-hover enabled:hover:border-primary-hover",
  secondary: "bg-surface-2 border-border-strong text-fg hover:bg-surface-3",
  neutral: "bg-surface-2 border-border-strong text-fg hover:bg-surface-3",
  danger: "bg-danger-bg border-danger-border text-danger hover:bg-danger-border hover:text-fg",
  ghost: "border-transparent bg-transparent text-fg-muted hover:text-fg",
  dashed:
    "border-dashed border-border-strong bg-transparent text-fg-muted hover:bg-surface-2 hover:border-fg-muted",
};

const SIZES: Record<Size, string> = {
  sm: "px-2.5 py-1 text-xs",
  md: "px-3 py-1.5",
  lg: "px-3.5 py-1.5",
  icon: "inline-flex h-7 w-7 items-center justify-center p-0",
};

// Shared with non-<button> elements (e.g. links) that should look like a Button.
export function buttonClass(variant: Variant = "neutral", size: Size = "md"): string {
  return `${BASE} ${VARIANTS[variant]} ${SIZES[size]}`;
}

export function Button({
  variant = "neutral",
  size = "md",
  pending = false,
  idleLabel,
  pendingLabel,
  disabled,
  className = "",
  children,
  ...rest
}: Props) {
  const content =
    pending && pendingLabel ? (
      <span className="inline-flex items-center gap-1.5">
        <Spinner />
        {pendingLabel}
      </span>
    ) : (
      (idleLabel ?? children)
    );
  return (
    <button
      {...rest}
      disabled={pending || disabled}
      className={`${buttonClass(variant, size)} ${className}`}
    >
      {content}
    </button>
  );
}

export function Spinner({ className = "" }: { className?: string }) {
  return (
    <span
      role="status"
      aria-label="loading"
      className={`inline-block h-3 w-3 animate-spin rounded-full border border-current border-r-transparent align-[-1px] ${className}`}
    />
  );
}
