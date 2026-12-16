import { describe, expect, test } from "bun:test";
import type { DirectorStatus } from "@/api/client";
import {
  attachCommand,
  mayAct,
  pauseButton,
  pauseText,
  withPermission,
} from "@/components/settings/directorPrefs";
import { ACCENTS, DEFAULT_ACCENT, parseAccent } from "@/hooks/useAccent";
import {
  clampFontSize,
  fontStack,
  parseTerminalPrefs,
  terminalColors,
  terminalFontSize,
} from "@/terminalStyle";

function status(over: Partial<DirectorStatus>): DirectorStatus {
  return { enabled: false, running: false, paused: false, ...over } as DirectorStatus;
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

describe("pause row", () => {
  test("follows the director's state like native", () => {
    expect(pauseButton(undefined)).toBeNull();
    expect(pauseButton(status({ running: true }))).toBe("Pause");
    expect(pauseText(status({ running: true }))).toStartWith("Running.");
    expect(pauseButton(status({ paused: true }))).toBe("Resume");
    expect(pauseText(status({ paused: true }))).toStartWith("Paused.");
    expect(pauseButton(status({ enabled: true }))).toBe("Start");
    expect(pauseText(status({ enabled: true }))).toStartWith("Exited on its own.");
    expect(pauseText(status({}))).toStartWith("Off.");
  });

  test("attach command names the board", () => {
    expect(attachCommand(7)).toBe("kanban director attach --board 7");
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
      background: "#102030",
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

  test("background override applies only when turned on", () => {
    const theme = { background: "#000000", foreground: "#d4d4d8" };
    expect(terminalColors({ useBackground: false, background: "#ffffff" }, theme)).toEqual(theme);
    expect(
      terminalColors({ useBackground: true, background: "#ffffff", foreground: "#111111" }, theme),
    ).toEqual({ background: "#ffffff", foreground: "#111111" });
  });
});

describe("accent preference", () => {
  test("defaults to blue and accepts every known accent preset", () => {
    expect(DEFAULT_ACCENT).toBe("blue");
    expect(parseAccent(null)).toBe("blue");
    expect(parseAccent("")).toBe("blue");
    expect(parseAccent("chartreuse")).toBe("blue");
    expect(parseAccent("red")).toBe("red");
    for (const accent of ACCENTS) {
      expect(parseAccent(accent)).toBe(accent);
    }
  });
});
