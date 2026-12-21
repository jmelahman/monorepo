import { describe, expect, test } from "bun:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { PhoneDictation } from "@/components/PhoneDictation";
import {
  appendTranscript,
  createDictation,
  describeSpeechError,
  speechInputSupported,
  speechRecognitionCtor,
  transcriptFromResults,
  type SpeechErrorEventLike,
  type SpeechRecognitionCtor,
  type SpeechRecognitionLike,
  type SpeechResultEventLike,
  type SpeechResultLike,
} from "@/components/phoneSpeech";

function result(transcript: string, isFinal: boolean): SpeechResultLike {
  return Object.assign([{ transcript }], { isFinal });
}

function resultsEvent(results: SpeechResultLike[]): SpeechResultEventLike {
  return { results };
}

class StubRecognizer implements SpeechRecognitionLike {
  continuous = false;
  interimResults = false;
  lang = "";
  onresult: ((event: SpeechResultEventLike) => void) | null = null;
  onerror: ((event: SpeechErrorEventLike) => void) | null = null;
  onend: (() => void) | null = null;
  started = 0;
  stopped = 0;
  aborted = 0;
  throwOnStart = false;

  start() {
    this.started++;
    if (this.throwOnStart) throw new Error("busy");
  }
  stop() {
    this.stopped++;
  }
  abort() {
    this.aborted++;
  }
  emitResults(results: SpeechResultLike[]) {
    this.onresult?.(resultsEvent(results));
  }
  emitError(error: string) {
    this.onerror?.({ error });
  }
  emitEnd() {
    this.onend?.();
  }
}

function stubbedCtor(): {
  ctor: SpeechRecognitionCtor;
  instances: StubRecognizer[];
} {
  const instances: StubRecognizer[] = [];
  class Ctor extends StubRecognizer {
    constructor() {
      super();
      instances.push(this);
    }
  }
  return { ctor: Ctor, instances };
}

describe("speech feature detection", () => {
  test("detects the standard and webkit-prefixed APIs", () => {
    class Standard {}
    class Webkit {}
    expect(speechInputSupported({})).toBe(false);
    expect(speechRecognitionCtor({})).toBeNull();
    expect(speechInputSupported({ webkitSpeechRecognition: Webkit })).toBe(true);
    expect(speechRecognitionCtor({ webkitSpeechRecognition: Webkit })).toBe(Webkit);
    expect(
      speechRecognitionCtor({
        SpeechRecognition: Standard,
        webkitSpeechRecognition: Webkit,
      }),
    ).toBe(Standard);
  });

  test("hides the mic button when the API is absent", () => {
    const html = renderToStaticMarkup(
      createElement(PhoneDictation, { value: "", onChange: () => {}, scope: {} }),
    );
    expect(html).toBe("");
  });

  test("shows the mic button and privacy hint when the API is present", () => {
    class StubSpeech {}
    const html = renderToStaticMarkup(
      createElement(PhoneDictation, {
        value: "",
        onChange: () => {},
        scope: { webkitSpeechRecognition: StubSpeech },
      }),
    );
    expect(html).toContain('aria-label="Dictate note"');
    expect(html).toContain("audio may be sent to the cloud");
  });
});

describe("transcript helpers", () => {
  test("appends recognised text to an existing draft with one space", () => {
    expect(appendTranscript("", "hello")).toBe("hello");
    expect(appendTranscript("draft", "hello")).toBe("draft hello");
    expect(appendTranscript("draft ", " hello ")).toBe("draft hello");
    expect(appendTranscript("draft\n", "hello")).toBe("draft\nhello");
    expect(appendTranscript("draft", "   ")).toBe("draft");
  });

  test("splits cumulative results into final and interim text", () => {
    expect(transcriptFromResults([result("hello", true), result("world", false)])).toEqual({
      final: "hello",
      interim: "world",
    });
    expect(transcriptFromResults([result("one", true), result("two", true)])).toEqual({
      final: "one two",
      interim: "",
    });
  });

  test("maps recognizer errors to readable messages", () => {
    expect(describeSpeechError("not-allowed")).toBe("Microphone permission was denied.");
    expect(describeSpeechError("no-speech")).toBe("No speech was detected.");
    expect(describeSpeechError("network")).toBe("Speech recognition network error.");
    expect(describeSpeechError("aborted")).toBe("");
    expect(describeSpeechError("weird")).toBe("Speech recognition failed (weird).");
  });
});

describe("dictation with a stubbed recognizer", () => {
  test("fills the text box with final and interim transcript, never submitting", () => {
    const { ctor, instances } = stubbedCtor();
    let text = "existing draft";
    const listening: boolean[] = [];
    const errors: string[] = [];
    const dictation = createDictation({
      ctor,
      getText: () => text,
      onChange: (next) => {
        text = next;
      },
      onListeningChange: (on) => listening.push(on),
      onError: (message) => errors.push(message),
      lang: "en-GB",
    });

    dictation.start();
    expect(dictation.isListening()).toBe(true);
    expect(listening).toEqual([true]);
    const rec = instances[0];
    expect(rec.started).toBe(1);
    expect(rec.continuous).toBe(true);
    expect(rec.interimResults).toBe(true);
    expect(rec.lang).toBe("en-GB");

    rec.emitResults([result("hello", true)]);
    expect(text).toBe("existing draft hello");

    rec.emitResults([result("hello", true), result("there", false)]);
    expect(text).toBe("existing draft hello there");

    rec.emitResults([result("hello there", true)]);
    expect(text).toBe("existing draft hello there");

    expect(errors).toEqual([]);
    expect(listening).toEqual([true]);
  });

  test("stops cleanly on tap again and on error", () => {
    const { ctor, instances } = stubbedCtor();
    const listening: boolean[] = [];
    const errors: string[] = [];
    const dictation = createDictation({
      ctor,
      getText: () => "",
      onChange: () => {},
      onListeningChange: (on) => listening.push(on),
      onError: (message) => errors.push(message),
    });

    dictation.start();
    dictation.stop();
    expect(instances[0].stopped).toBe(1);
    instances[0].emitEnd();
    expect(dictation.isListening()).toBe(false);
    expect(listening).toEqual([true, false]);

    dictation.start();
    const second = instances[1];
    second.emitError("not-allowed");
    expect(errors).toEqual(["Microphone permission was denied."]);
    expect(dictation.isListening()).toBe(false);
    expect(listening).toEqual([true, false, true, false]);
    // Handlers are detached after finishing, so a late event is ignored.
    second.emitResults([result("late", true)]);
  });

  test("dispose aborts an active recognizer and ignores late events", () => {
    const { ctor, instances } = stubbedCtor();
    let text = "draft";
    const listening: boolean[] = [];
    const dictation = createDictation({
      ctor,
      getText: () => text,
      onChange: (next) => {
        text = next;
      },
      onListeningChange: (on) => listening.push(on),
    });

    dictation.start();
    const rec = instances[0];
    const resultHandler = rec.onresult;
    dictation.dispose();
    expect(rec.aborted).toBe(1);
    expect(rec.onresult).toBeNull();
    expect(rec.onerror).toBeNull();
    expect(rec.onend).toBeNull();
    expect(dictation.isListening()).toBe(false);
    expect(listening).toEqual([true, false]);
    resultHandler?.(resultsEvent([result("should be ignored", true)]));
    expect(text).toBe("draft");
  });

  test("reports a recognizer start failure without staying in listening state", () => {
    const { ctor, instances } = stubbedCtor();
    const listening: boolean[] = [];
    const errors: string[] = [];
    const dictation = createDictation({
      ctor,
      getText: () => "",
      onChange: () => {},
      onListeningChange: (on) => listening.push(on),
      onError: (message) => errors.push(message),
    });
    class Throwing extends StubRecognizer {
      constructor() {
        super();
        instances.push(this);
        this.throwOnStart = true;
      }
    }
    const throwingDictation = createDictation({
      ctor: Throwing as SpeechRecognitionCtor,
      getText: () => "",
      onChange: () => {},
      onListeningChange: (on) => listening.push(on),
      onError: (message) => errors.push(message),
    });
    throwingDictation.start();
    expect(errors).toEqual(["Could not start speech recognition."]);
    expect(throwingDictation.isListening()).toBe(false);
    expect(listening).toEqual([true, false]);

    // A normal start still works after the failure path was exercised.
    dictation.start();
    expect(dictation.isListening()).toBe(true);
  });
});
