// Computes Progress compare diffs off the main thread. See progressCompare.ts.
import { computePairDiff } from "./progressCompare";

type Request = { id: number; urlA: string; urlB: string };

type WorkerScope = {
  onmessage: ((e: MessageEvent<Request>) => void) | null;
  postMessage(message: unknown, transfer?: Transferable[]): void;
};

const scope = self as unknown as WorkerScope;

scope.onmessage = (e) => {
  const { id, urlA, urlB } = e.data;
  computePairDiff(urlA, urlB).then(
    (diff) => scope.postMessage({ id, diff }, [diff.data.buffer]),
    (err: unknown) => scope.postMessage({ id, error: String(err) }),
  );
};
