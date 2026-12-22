import { useEffect, useRef, useState } from "react";
import { videoFirstFrameUrl } from "@/media";
import {
  pairDiff,
  pairPreviewLayout,
  type CompareMode,
  type DiffStyle,
  type PairDiff,
} from "../progressCompare";
import { StillCheckbox, stillSelectedClass, useStillSelect } from "./Selection";
import { type BoardProgressStill, isVideoStill, stillUrl } from "./helpers";

function Tag({ children, className = "" }: { children: React.ReactNode; className?: string }) {
  return (
    <span
      className={`pointer-events-none absolute top-2 bg-black/70 px-2 py-0.5 font-mono text-[12px] text-fg-soft ${className}`}
    >
      {children}
    </span>
  );
}

// One A/B preview card: in select mode a click anywhere on it toggles
// that side's still.
function PairPreview({
  item,
  name,
  tag,
  width,
  onBroken,
}: {
  item: BoardProgressStill;
  name: string;
  tag: string;
  width?: string;
  onBroken: (item: BoardProgressStill) => void;
}) {
  const { selecting, selected, onClick } = useStillSelect(item);
  const url = stillUrl(item);
  const isVideo = isVideoStill(item.still);
  return (
    // Pointer shortcut for the checkbox, which stays the keyboard path; the
    // card itself is deliberately not focusable.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
    <div
      onClick={onClick}
      style={{ width }}
      className={`relative aspect-video min-w-0 overflow-hidden bg-bg ${selecting ? "cursor-pointer" : ""} ${selected ? stillSelectedClass : ""}`}
    >
      {isVideo ? (
        <video
          key={url}
          src={videoFirstFrameUrl(url)}
          controls
          preload="metadata"
          playsInline
          aria-label={`${item.still.caption} (${tag}: ${name})`}
          onError={() => onBroken(item)}
          className="h-full w-full bg-black object-contain"
        >
          <track kind="captions" />
        </video>
      ) : (
        <img
          src={url}
          alt={`${item.still.caption} (${tag}: ${name})`}
          onError={() => onBroken(item)}
          className="h-full w-full object-contain"
        />
      )}
      <StillCheckbox item={item} version={`${tag}: ${name}`} />
      <Tag className="left-2">
        {tag} · {name}
      </Tag>
    </div>
  );
}

export function CompareStage({
  zoom,
  mode,
  a,
  aName,
  b,
  bName,
  wipe,
  onWipe,
  diffStyle,
  gain,
  onBroken,
}: {
  zoom: number;
  mode: CompareMode;
  a: BoardProgressStill;
  aName: string;
  b: BoardProgressStill;
  bName: string;
  wipe: number;
  onWipe: (pct: number) => void;
  diffStyle: DiffStyle;
  gain: number;
  onBroken: (item: BoardProgressStill) => void;
}) {
  const urlA = stillUrl(a);
  const urlB = stillUrl(b);
  // A's own aspect ratio sizes the overlay box; B is stretched to it.
  const [aspect, setAspect] = useState<{ url: string; ratio: number } | null>(null);
  const ratio = aspect?.url === urlA ? aspect.ratio : 16 / 9;
  const onALoad = (e: React.SyntheticEvent<HTMLImageElement>) => {
    const img = e.currentTarget;
    if (img.naturalWidth > 0 && img.naturalHeight > 0) {
      setAspect({ url: urlA, ratio: img.naturalWidth / img.naturalHeight });
    }
  };
  const dragging = useRef(false);
  const wipeFrom = (e: React.PointerEvent<HTMLDivElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    if (rect.width <= 0) return;
    onWipe(Math.round(Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width)) * 1000) / 10);
  };

  // In select mode a click on the composite stage toggles the side it hit:
  // left of the wipe split is A, right is B (halves in difference mode).
  // The checkboxes stop their own clicks, so they never toggle twice.
  const selA = useStillSelect(a);
  const selB = useStillSelect(b);
  const selecting = selA.selecting;
  const toggleCompareSide = (e: React.MouseEvent<HTMLElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const split = mode === "wipe" ? (rect.width * wipe) / 100 : rect.width / 2;
    (e.clientX - rect.left < split ? selA : selB).onClick?.();
  };

  if (mode !== "stacked" && (isVideoStill(a.still) || isVideoStill(b.still))) {
    return (
      <div className="flex aspect-video w-full items-center justify-center border border-border bg-[#0a0a0a] px-4 text-center font-mono text-[13px] text-fg-dim">
        Wipe and difference compare are only available for stills. Use Side by side to compare
        clips.
      </div>
    );
  }

  if (mode === "stacked") {
    const layout = pairPreviewLayout(zoom);
    return (
      <div className={`${layout.className} gap-2.5`} style={{ width: layout.width }}>
        {(
          [
            [a, aName, "A"],
            [b, bName, "B"],
          ] as const
        ).map(([item, name, tag]) => (
          <PairPreview
            key={tag}
            item={item}
            name={name}
            tag={tag}
            width={layout.width}
            onBroken={onBroken}
          />
        ))}
      </div>
    );
  }

  const checkboxes = (
    <div className="absolute bottom-2 left-2 z-10 flex gap-2">
      <StillCheckbox item={a} version={`A: ${aName}`} inline />
      <StillCheckbox item={b} version={`B: ${bName}`} inline />
    </div>
  );
  const box = "relative w-full overflow-hidden bg-black";
  if (mode === "wipe") {
    return (
      // Clicking the stage in select mode toggles the side that was hit;
      // the inline checkboxes are the keyboard path.
      // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
      <div
        data-testid="compare-wipe"
        onClick={selecting ? toggleCompareSide : undefined}
        className={`${box} touch-none select-none ${selecting ? "cursor-pointer" : "cursor-ew-resize"}`}
        style={{ aspectRatio: ratio }}
        onPointerDown={(e) => {
          if (selecting) return;
          dragging.current = true;
          e.currentTarget.setPointerCapture(e.pointerId);
          wipeFrom(e);
        }}
        onPointerMove={(e) => dragging.current && wipeFrom(e)}
        onPointerUp={() => (dragging.current = false)}
        onPointerCancel={() => (dragging.current = false)}
      >
        <img
          src={urlA}
          alt={`${a.still.caption} (A: ${aName})`}
          draggable={false}
          onLoad={onALoad}
          onError={() => onBroken(a)}
          className="absolute inset-0 h-full w-full object-fill"
        />
        <img
          src={urlB}
          alt={`${b.still.caption} (B: ${bName})`}
          draggable={false}
          onError={() => onBroken(b)}
          className="absolute inset-0 h-full w-full object-fill"
          style={{ clipPath: `inset(0 0 0 ${wipe}%)` }}
        />
        <div
          className="pointer-events-none absolute inset-y-0 w-0.5 -translate-x-1/2 bg-white shadow-[0_0_6px_rgba(0,0,0,0.8)]"
          style={{ left: `${wipe}%` }}
        >
          <div className="absolute top-1/2 left-1/2 flex h-8 w-8 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full border-2 border-white bg-black/60 font-mono text-[12px] text-white">
            ⇔
          </div>
        </div>
        {checkboxes}
        <Tag className="left-2">A · {aName}</Tag>
        <Tag className="right-2">B · {bName}</Tag>
      </div>
    );
  }

  return (
    // Clicking the stage in select mode toggles the side that was hit;
    // the inline checkboxes are the keyboard path.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
    <div
      data-testid="compare-diff"
      onClick={selecting ? toggleCompareSide : undefined}
      className={`${box} ${selecting ? "cursor-pointer" : ""}`}
      style={{ aspectRatio: ratio }}
    >
      {/* Hidden A image just to learn A's aspect ratio for the box. */}
      <img
        src={urlA}
        alt=""
        aria-hidden
        onLoad={onALoad}
        onError={() => onBroken(a)}
        className="hidden"
      />
      {diffStyle === "tint" && (
        <img
          src={urlB}
          alt={`${b.still.caption} (B: ${bName})`}
          onError={() => onBroken(b)}
          className="absolute inset-0 h-full w-full object-fill [filter:grayscale(1)_brightness(0.35)]"
        />
      )}
      {checkboxes}
      <DiffCanvas urlA={urlA} urlB={urlB} style={diffStyle} gain={gain} />
      <Tag className="left-2">
        |{aName} − {bName}|{diffStyle === "tint" ? " over B" : ""}
      </Tag>
    </div>
  );
}

type DiffState =
  | { key: string; status: "loading" }
  | { key: string; status: "ready"; diff: PairDiff }
  | { key: string; status: "error"; message: string };

function DiffCanvas({
  urlA,
  urlB,
  style,
  gain,
}: {
  urlA: string;
  urlB: string;
  style: DiffStyle;
  gain: number;
}) {
  const key = `${urlA}\n${urlB}`;
  const [state, setState] = useState<DiffState>({ key, status: "loading" });
  const canvasRef = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    let live = true;
    pairDiff(urlA, urlB).then(
      (diff) => live && setState({ key, status: "ready", diff }),
      (err: unknown) => live && setState({ key, status: "error", message: String(err) }),
    );
    return () => {
      live = false;
    };
  }, [key, urlA, urlB]);

  const ready = state.key === key && state.status === "ready" ? state.diff : null;
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || !ready) return;
    canvas.width = ready.width;
    canvas.height = ready.height;
    canvas
      .getContext("2d")
      ?.putImageData(new ImageData(ready.data, ready.width, ready.height), 0, 0);
    // Switching style mounts a fresh canvas, which must be painted again.
  }, [ready, style]);

  const current = state.key === key ? state : { key, status: "loading" as const };
  // Amplifying and tinting are CSS filters on the cached diff, so dragging
  // the slider never recomputes it. Tint: the grey delta multiplied by a hot
  // pink, then screened over the dimmed B.
  return (
    <>
      {style === "abs" ? (
        <canvas
          ref={canvasRef}
          aria-label="Difference between A and B"
          className="absolute inset-0 h-full w-full"
          style={{ filter: `brightness(${gain})` }}
        />
      ) : (
        <div className="absolute inset-0 [isolation:isolate] mix-blend-screen">
          <canvas
            ref={canvasRef}
            aria-label="Changed pixels tinted over B"
            className="absolute inset-0 h-full w-full bg-black"
            style={{ filter: `grayscale(1) brightness(${gain * 1.5})` }}
          />
          <div className="absolute inset-0 bg-[#ff2bd6] mix-blend-multiply" />
        </div>
      )}
      {current.status !== "ready" && (
        <div className="absolute inset-0 flex items-center justify-center font-mono text-[13px] text-fg-dim">
          {current.status === "loading" ? "Computing difference…" : "Difference unavailable"}
        </div>
      )}
      {ready && (
        <span className="pointer-events-none absolute right-2 bottom-2 bg-black/70 px-2 py-0.5 font-mono text-[12px] text-fg-soft">
          {(ready.changed * 100).toFixed(1)}% changed · {ready.width}×{ready.height}
        </span>
      )}
    </>
  );
}
