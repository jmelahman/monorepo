import { describe, expect, test } from "bun:test";
import type { PauseState } from "@/api/client";
import {
  mayAct,
  pauseEverythingButton,
  pauseEverythingText,
  withPermission,
} from "@/components/settings/directorPrefs";
import { ACCENT_LABELS, ACCENTS, DEFAULT_ACCENT, parseAccent } from "@/hooks/useAccent";
import {
  clampFontSize,
  fontStack,
  parseTerminalPrefs,
  terminalColors,
  terminalFontSize,
} from "@/terminalStyle";

function pauseState(paused: boolean): PauseState {
  return { paused };
}

describe("director permissions", () => {
  test("everything is allowed when nothing is forbidden", () => {
    expect(mayAct(undefined, "workers")).toBe(true);
    expect(mayAct([], "land")).toBe(true);
    expect(mayAct(["land"], "land")).toBe(false);
  });

  test("withPermission keeps the server's order and drops repeats", () => {
    expect(withPermission(undefined, "land", false)).toEqual(["land"]);
    expect(withPermission(["land"], "workers", false)).toEqual(["workers", "land"]);
    expect(withPermission(["land", "land", "jobs"], "jobs", true)).toEqual(["land"]);
    expect(withPermission(["workers"], "workers", true)).toEqual([]);
  });
});

describe("pause everything row", () => {
  test("follows the global pause state like native", () => {
    expect(pauseEverythingButton(undefined)).toBeNull();
    expect(pauseEverythingButton(pauseState(false))).toBe("Pause everything");
    expect(pauseEverythingText(pauseState(false))).toStartWith("Running.");
    expect(pauseEverythingButton(pauseState(true))).toBe("Resume everything");
    expect(pauseEverythingText(pauseState(true))).toStartWith("Paused.");
  });
});

describe("terminal prefs", () => {
  test("parse drops malformed values and never throws", () => {
    expect(parseTerminalPrefs(null)).toEqual({ useBackground: false });
    expect(parseTerminalPrefs("{nope")).toEqual({ useBackground: false });
    expect(parseTerminalPrefs("42")).toEqual({ useBackground: false });
    expect(
      parseTerminalPrefs(
        JSON.stringify({
          fontFamily: "  JetBrains Mono ",
          fontSize: 100,
          foreground: "red",
          background: "#102030",
          useBackground: true,
        }),
      ),
    ).toEqual({
      fontFamily: "JetBrains Mono",
      fontSize: 48,
      useBackground: true,
    });
  });

  test("font size rounds to half pixels within range", () => {
    expect(clampFontSize(2)).toBe(6);
    expect(clampFontSize(13.3)).toBe(13.5);
    expect(terminalFontSize({ useBackground: false })).toBe(13);
  });

  test("fontStack quotes, dedupes and appends the Studio fallbacks", () => {
    expect(fontStack(undefined)).toBe('"IBM Plex Mono", "DejaVu Sans Mono", monospace');
    expect(fontStack(`'Fira Code', monospace, ibm plex mono`)).toBe(
      '"Fira Code", "ibm plex mono", "DejaVu Sans Mono", monospace',
    );
    expect(fontStack('Odd"Name')).toStartWith('"Odd\\"Name", ');
  });

  test("the background is always the theme's; only the text color overrides", () => {
    const theme = { background: "#000000", foreground: "#d4d4d8" };
    expect(terminalColors({ useBackground: false }, theme)).toEqual(theme);
    expect(terminalColors({ useBackground: true, foreground: "#111111" }, theme)).toEqual({
      background: "#000000",
      foreground: "#111111",
    });
  });
});

describe("accent preference", () => {
  test("matches native's six presets with Sky as the default", () => {
    expect([...ACCENTS]).toEqual(["sky", "red", "orange", "amber", "green", "violet"]);
    expect(ACCENTS.map((a) => ACCENT_LABELS[a])).toEqual([
      "Sky",
      "Red",
      "Orange",
      "Amber",
      "Green",
      "Violet",
    ]);
    expect(DEFAULT_ACCENT).toBe("sky");
    expect(parseAccent(null)).toBe("sky");
    expect(parseAccent("")).toBe("sky");
    expect(parseAccent("chartreuse")).toBe("sky");
    expect(parseAccent("red")).toBe("red");
    for (const accent of ACCENTS) {
      expect(parseAccent(accent)).toBe(accent);
    }
  });

  test("a preset from before the native six falls back to Sky", () => {
    for (const old of ["blue", "teal", "indigo", "purple", "pink"]) {
      expect(parseAccent(old)).toBe("sky");
    }
  });
});
