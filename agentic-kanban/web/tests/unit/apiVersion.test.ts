import { afterEach, describe, expect, test } from "bun:test";
import {
  API_VERSION_HEADER,
  WEB_API_VERSION,
  apiVersionMismatch,
  compareApiVersion,
  resetApiVersionMismatch,
} from "@/api/apiVersion";
import { api } from "@/api/client";

describe("compareApiVersion", () => {
  test("matching versions are no mismatch", () => {
    expect(compareApiVersion(String(WEB_API_VERSION))).toBeNull();
  });

  test("a newer server means this page is stale", () => {
    expect(compareApiVersion("3", 2)).toEqual({ kind: "server-newer", server: 3, client: 2 });
  });

  test("an older server is reported as older", () => {
    expect(compareApiVersion("1", 2)).toEqual({ kind: "server-older", server: 1, client: 2 });
  });

  test("a server that sends no version counts as 0", () => {
    expect(compareApiVersion(null, 1)).toEqual({ kind: "server-older", server: 0, client: 1 });
  });

  test("an unreadable value is ignored", () => {
    expect(compareApiVersion("banana", 1)).toBeNull();
  });
});

describe("request() records the server's API version", () => {
  const realFetch = globalThis.fetch;
  afterEach(() => {
    globalThis.fetch = realFetch;
    resetApiVersionMismatch();
  });

  function serve(status: number, headers: Record<string, string>) {
    globalThis.fetch = (async () =>
      new Response(status === 200 ? "[]" : "boom", { status, headers })) as typeof fetch;
  }

  test("an older server shows a mismatch", async () => {
    serve(200, { [API_VERSION_HEADER]: String(WEB_API_VERSION - 1) });
    await api.listBoards();
    expect(apiVersionMismatch.get()).toEqual({
      kind: "server-older",
      server: WEB_API_VERSION - 1,
      client: WEB_API_VERSION,
    });
  });

  test("a newer server marks the page stale, and a match clears it", async () => {
    serve(200, { [API_VERSION_HEADER]: String(WEB_API_VERSION + 1) });
    await api.listBoards();
    expect(apiVersionMismatch.get()?.kind).toBe("server-newer");

    serve(200, { [API_VERSION_HEADER]: String(WEB_API_VERSION) });
    await api.listBoards();
    expect(apiVersionMismatch.get()).toBeNull();
  });

  test("an error from something in front of the server is not a mismatch", async () => {
    serve(502, {});
    await expect(api.listBoards()).rejects.toThrow();
    expect(apiVersionMismatch.get()).toBeNull();
  });
});
