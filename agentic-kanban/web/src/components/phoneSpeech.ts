// Web Speech API feature detection and a small dictation controller kept
// separate from React so the transcript-to-composer behaviour is testable with
// a stubbed recognizer.

export type SpeechResultAlternativeLike = { transcript?: string };
export type SpeechResultLike = ArrayLike<SpeechResultAlternativeLike> & { isFinal: boolean };
export type SpeechResultEventLike = { results: ArrayLike<SpeechResultLike> };
export type SpeechErrorEventLike = { error?: string; message?: string };

export interface SpeechRecognitionLike {
  continuous: boolean;
  interimResults: boolean;
  lang: string;
  onresult: ((event: SpeechResultEventLike) => void) | null;
  onerror: ((event: SpeechErrorEventLike) => void) | null;
  onend: (() => void) | null;
  start(): void;
  stop(): void;
  abort?(): void;
}

export type SpeechRecognitionCtor = new () => SpeechRecognitionLike;

type SpeechGlobal = {
  SpeechRecognition?: SpeechRecognitionCtor;
  webkitSpeechRecognition?: SpeechRecognitionCtor;
};

// speechRecognitionCtor returns the browser's recognizer constructor when one
// is available (standard name first, then the webkit prefix).
export function speechRecognitionCtor(scope: unknown = globalThis): SpeechRecognitionCtor | null {
  const g = (scope ?? {}) as SpeechGlobal;
  return g.SpeechRecognition ?? g.webkitSpeechRecognition ?? null;
}

export function speechInputSupported(scope: unknown = globalThis): boolean {
  return speechRecognitionCtor(scope) !== null;
}

// appendTranscript joins recognised speech onto whatever draft is already in
// the composer, adding a single separating space when needed.
export function appendTranscript(base: string, transcript: string): string {
  const addition = transcript.trim();
  if (!addition) return base;
  if (!base) return addition;
  const sep = /\s$/.test(base) ? "" : " ";
  return `${base}${sep}${addition}`;
}

// transcriptFromResults turns the cumulative SpeechRecognition results list
// into final and interim text for the current session.
export function transcriptFromResults(results: ArrayLike<SpeechResultLike>): {
  final: string;
  interim: string;
} {
  const finalParts: string[] = [];
  const interimParts: string[] = [];
  for (let i = 0; i < results.length; i++) {
    const result = results[i];
    const text = (result?.[0]?.transcript ?? "").trim();
    if (!text) continue;
    if (result.isFinal) finalParts.push(text);
    else interimParts.push(text);
  }
  return { final: finalParts.join(" "), interim: interimParts.join(" ") };
}

export function describeSpeechError(error?: string): string {
  switch (error) {
    case "aborted":
      return "";
    case "not-allowed":
    case "service-not-allowed":
      return "Microphone permission was denied.";
    case "audio-capture":
      return "No microphone was found.";
    case "no-speech":
      return "No speech was detected.";
    case "network":
      return "Speech recognition network error.";
    case "language-not-supported":
      return "Speech language is not supported.";
    default:
      return error ? `Speech recognition failed (${error}).` : "Speech recognition failed.";
  }
}

export type DictationOptions = {
  ctor: SpeechRecognitionCtor;
  getText: () => string;
  onChange: (text: string) => void;
  onListeningChange?: (listening: boolean) => void;
  onError?: (message: string) => void;
  lang?: string;
};

export type Dictation = {
  start(): void;
  stop(): void;
  dispose(): void;
  isListening(): boolean;
};

// createDictation drives one recognizer session. Results only update the
// composer draft via onChange; nothing is submitted automatically.
export function createDictation(options: DictationOptions): Dictation {
  let recognition: SpeechRecognitionLike | null = null;
  let active = false;
  let baseText = "";

  const detach = (rec: SpeechRecognitionLike) => {
    rec.onresult = null;
    rec.onerror = null;
    rec.onend = null;
  };

  const finish = () => {
    if (!active) return;
    active = false;
    if (recognition) detach(recognition);
    options.onListeningChange?.(false);
  };

  const start = () => {
    if (active) return;
    baseText = options.getText();
    let rec: SpeechRecognitionLike;
    try {
      rec = new options.ctor();
    } catch {
      options.onError?.("Could not start speech recognition.");
      return;
    }
    recognition = rec;
    rec.continuous = true;
    rec.interimResults = true;
    rec.lang = options.lang || "en-US";
    rec.onresult = (event) => {
      if (!active) return;
      const { final, interim } = transcriptFromResults(event.results);
      const transcript = final && interim ? `${final} ${interim}` : final || interim;
      options.onChange(appendTranscript(baseText, transcript));
    };
    rec.onerror = (event) => {
      const message = describeSpeechError(event?.error);
      finish();
      if (message) options.onError?.(message);
    };
    rec.onend = () => {
      finish();
    };
    active = true;
    options.onListeningChange?.(true);
    try {
      rec.start();
    } catch {
      finish();
      options.onError?.("Could not start speech recognition.");
    }
  };

  const stop = () => {
    if (!active || !recognition) return;
    try {
      recognition.stop();
    } catch {
      finish();
    }
  };

  const dispose = () => {
    const rec = recognition;
    if (!rec) return;
    const wasActive = active;
    active = false;
    detach(rec);
    if (wasActive) {
      try {
        (rec.abort ?? rec.stop).call(rec);
      } catch {
        // The recognizer is already gone; nothing else to clean up.
      }
      options.onListeningChange?.(false);
    }
    recognition = null;
  };

  return {
    start,
    stop,
    dispose,
    isListening: () => active,
  };
}
