import { useEffect, useRef, useState } from "react";
import {
  createDictation,
  speechInputSupported,
  speechRecognitionCtor,
  type Dictation,
} from "./phoneSpeech";

// PhoneDictation is the mic button and privacy/error hint for the phone
// director composer. It renders nothing when the browser has no Web Speech
// API. Recognised speech is only written back into the draft via onChange;
// the user still has to review and send it.
export function PhoneDictation({
  value,
  onChange,
  scope = globalThis,
}: {
  value: string;
  onChange: (text: string) => void;
  scope?: unknown;
}) {
  const [supported] = useState(() => speechInputSupported(scope));
  const [listening, setListening] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const dictationRef = useRef<Dictation | null>(null);

  useEffect(() => {
    return () => {
      dictationRef.current?.dispose();
      dictationRef.current = null;
    };
  }, []);

  if (!supported) return null;

  const toggle = () => {
    if (listening) {
      dictationRef.current?.stop();
      return;
    }
    const ctor = speechRecognitionCtor(scope);
    if (!ctor) return;
    setError(null);
    dictationRef.current?.dispose();
    const dictation = createDictation({
      ctor,
      getText: () => value,
      onChange,
      onListeningChange: setListening,
      onError: (message) => setError(message),
      lang: typeof navigator !== "undefined" ? navigator.language : undefined,
    });
    dictationRef.current = dictation;
    dictation.start();
  };

  return (
    <>
      <button
        type="button"
        onClick={toggle}
        aria-label={listening ? "Stop dictation" : "Dictate note"}
        aria-pressed={listening}
        title={listening ? "Stop dictation" : "Dictate note"}
        className={`col-start-3 row-start-1 flex h-[44px] w-[44px] shrink-0 items-center justify-center border transition-colors focus-visible:border-accent-500 ${
          listening
            ? "border-accent-500 bg-accent-500 text-bg"
            : "border-border-strong text-accent-500 hover:border-accent-500 hover:bg-accent-500/10"
        }`}
      >
        <svg
          viewBox="0 0 24 24"
          width="18"
          height="18"
          fill="none"
          stroke="currentColor"
          strokeWidth="2"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <rect x="9" y="2" width="6" height="11" rx="3" />
          <path d="M5 10a7 7 0 0 0 14 0" />
          <line x1="12" y1="17" x2="12" y2="22" />
          <line x1="8" y1="22" x2="16" y2="22" />
        </svg>
      </button>
      <p
        className={`col-span-3 row-start-2 font-mono text-[10.5px] leading-snug ${
          error ? "text-danger" : "text-fg-dim"
        }`}
      >
        {error ??
          (listening
            ? "Listening… tap the mic to stop. Audio may be sent to a cloud speech service."
            : "Voice input uses your browser's speech service; audio may be sent to the cloud.")}
      </p>
    </>
  );
}
