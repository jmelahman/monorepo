import { lazy } from "react";

// DiffPanel pulls in @pierre/diffs + Shiki; lazy-load it so that weight only
// lands when the diff tab is first opened, not in the initial bundle. The
// importer is shared so SessionView can prefetch the chunk in the background
// (see the effect below) — by the time the user opens the diff tab the JS is
// already parsed, not downloading behind the Suspense fallback.
export const importDiffPanel = () => import("../DiffPanel");
export const DiffPanel = lazy(() => importDiffPanel().then((m) => ({ default: m.DiffPanel })));
