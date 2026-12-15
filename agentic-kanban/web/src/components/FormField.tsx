import type { InputHTMLAttributes, ReactNode } from "react";

export function FormField({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: ReactNode;
  children: ReactNode;
}) {
  return (
    // children slot holds the control at runtime.
    <label className="flex flex-col gap-1">
      <span className="text-xs text-fg-muted">{label}</span>
      {children}
      {hint && <span className="text-xs text-fg-muted">{hint}</span>}
    </label>
  );
}

export function FormInput({
  mono,
  className,
  ...props
}: InputHTMLAttributes<HTMLInputElement> & { mono?: boolean }) {
  const cls = [
    "border border-border-strong bg-bg px-2.5 py-1.5 text-fg",
    mono && "font-mono",
    className,
  ]
    .filter(Boolean)
    .join(" ");
  return <input className={cls} {...props} />;
}
