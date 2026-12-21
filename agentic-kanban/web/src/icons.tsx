import type { SVGProps } from "react";

type IconProps = SVGProps<SVGSVGElement> & { size?: number };

function baseProps({ size = 14, ...rest }: IconProps) {
  return {
    xmlns: "http://www.w3.org/2000/svg",
    width: size,
    height: size,
    viewBox: "0 0 24 24",
    fill: "none",
    stroke: "currentColor",
    strokeWidth: 2,
    strokeLinecap: "round" as const,
    strokeLinejoin: "round" as const,
    "aria-hidden": true,
    focusable: false,
    ...rest,
  };
}

// SlidersIcon — three tuning sliders, the settings-panel glyph on the header
// Settings button (the native header draws the same shape).
export function SlidersIcon(props: IconProps) {
  return (
    <svg {...baseProps(props)}>
      <line x1="3" y1="6" x2="12" y2="6" />
      <line x1="18" y1="6" x2="21" y2="6" />
      <circle cx="15" cy="6" r="2.5" />
      <line x1="3" y1="12" x2="5" y2="12" />
      <line x1="11" y1="12" x2="21" y2="12" />
      <circle cx="8" cy="12" r="2.5" />
      <line x1="3" y1="18" x2="14" y2="18" />
      <line x1="20" y1="18" x2="21" y2="18" />
      <circle cx="17" cy="18" r="2.5" />
    </svg>
  );
}

export function XIcon(props: IconProps) {
  return (
    <svg {...baseProps(props)}>
      <line x1="6" y1="6" x2="18" y2="18" />
      <line x1="18" y1="6" x2="6" y2="18" />
    </svg>
  );
}

// Window-style icons, drawn after the Adwaita window-*-symbolic glyphs the
// native client's Director and ticket pane headers use.
export function WindowMaximizeIcon(props: IconProps) {
  return (
    <svg {...baseProps(props)}>
      <rect x="5" y="5" width="14" height="14" rx="1.5" />
    </svg>
  );
}

export function WindowRestoreIcon(props: IconProps) {
  return (
    <svg {...baseProps(props)}>
      <rect x="4" y="8" width="12" height="12" rx="1.5" />
      <path d="M8 8V5.5A1.5 1.5 0 0 1 9.5 4h9A1.5 1.5 0 0 1 20 5.5v9a1.5 1.5 0 0 1-1.5 1.5H16" />
    </svg>
  );
}

export function WindowMinimizeIcon(props: IconProps) {
  return (
    <svg {...baseProps(props)}>
      <line x1="6" y1="18" x2="18" y2="18" />
    </svg>
  );
}

// Class for the quiet 28px window-icon buttons in the Director and ticket
// pane headers.
export const WINDOW_ICON_BUTTON_CLASS =
  "flex size-7 shrink-0 items-center justify-center text-fg-muted hover:text-accent-500";
