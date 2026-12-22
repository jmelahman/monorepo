# Playwright E2E rules

Read before changing anything under `web/tests/e2e/`.

## Browser, ports and fixtures

Run the suite headless through Bun from inside the project devShell:

```sh
nix develop .#default
cd web
bun run test:e2e
```

`web/bun.lock` resolves `@playwright/test` 1.65.1, which expects Chromium
159.0.8154.6 (revision 1255). The flake's nixpkgs ships Chromium 159.0.8154.58,
so there is no version match to point `PLAYWRIGHT_BROWSERS_PATH` at, and
Playwright's own downloaded Chromium cannot run on NixOS. Instead the devShell
puts its nixpkgs Chromium on `PATH` and exports `KANBAN_E2E_CHROMIUM` to that
binary; `web/playwright.config.ts` passes it to Chromium as
`launchOptions.executablePath`. Do not run `bun run test:e2e:install` on
NixOS. Outside NixOS that install command downloads the matching browser.

The config starts its own isolated backend (`fixtures/serve.sh`, with a private
HOME, git config, data dir and stub agent CLIs) on port 17474 and the frontend
on 5174, never the live server's 7474. Set `KANBAN_E2E_BACKEND_PORT` and
`KANBAN_E2E_FRONTEND_PORT` when another checkout's suite may already hold the
defaults. `serve.sh` takes the backend port and keeps its scratch root under
`/tmp/kanban-e2e-server-<port>`; keep those invariants when editing it.

## Use Page Objects, not inline locators

Every UI surface gets a class that owns its locators and exposes high-level
actions. Specs call methods on that class — they don't construct selectors
themselves.

- One class per surface (`StudioPage`, `PhonePage`, `AppSettingsPage`,
  `PtyTerminal`, …). Compose for nested surfaces:
  `studio.topBar.boardSwitch.click()` or `phone.openTicket(ticketId)`.
- Writing the first spec for a surface that has no page object? Build the
  page object first, then the spec.
- A spec should read like a description of what the user does, not a tour
  of the DOM.

```typescript
// ✅ Good
const phone = new PhonePage(page);
await phone.setViewport(375, 812);
await phone.goto();
await phone.openTickets();
await phone.openTicket(ticketId);
await expect(phone.ticketPane).toContainText(ticket.title);

// ❌ Bad
await page.goto("/");
await page.locator('[data-studio-ticket="42"]').click();
await expect(page.locator("[data-session-view]")).toContainText("title");
```

The payoff: a selector change touches one file instead of every spec that
hit the surface, and code review becomes "do the user steps make sense?"
rather than "is this selector still right?"

## Assert with auto-retrying matchers, never with single-shot reads

`expect(locator).*` retries until it passes or the timeout fires.
`locator.getAttribute()`, `locator.textContent()`, `locator.count()`,
`page.evaluate()`, and the rest of the read APIs are one-shot snapshots —
they look at the DOM once and pass or fail on whatever happens to be there
at that instant. If the value can change from a React render, an effect,
or a microtask, that snapshot read is a flake waiting to happen.

| Asserting on | Use                                                  | Not                                       |
| ------------ | ---------------------------------------------------- | ----------------------------------------- |
| Attribute    | `expect(loc).toHaveAttribute(name, val)`             | `loc.getAttribute(name)` + `expect(...)`  |
| Class        | `expect(loc).toHaveClass(/re/)` / `.not.toHaveClass` | `evaluate(el => el.classList.contains())` |
| Text         | `expect(loc).toHaveText(...)` / `.toContainText`     | `loc.textContent()` + `expect(...)`       |
| Count        | `expect(loc).toHaveCount(n)`                         | `loc.count()` + `expect(...)`             |
| Visibility   | `expect(loc).toBeVisible()` / `.toBeHidden()`        | manual `isVisible()` checks               |
| Input value  | `expect(loc).toHaveValue(...)`                       | `loc.inputValue()` + `expect(...)`        |

```typescript
// ✅ retries until the attribute settles
await expect(card).toHaveAttribute("data-status", "idle");

// ❌ one-shot — flakes if the status updates a tick later
expect(await card.getAttribute("data-status")).toBe("idle");
```

The single-shot APIs are fine when you need the value for control flow
inside the spec (branching, logging) — just don't pin an assertion about
async state to them. If a standard matcher doesn't cover what you need,
reach for `expect.poll(...)` so the assertion still retries.
