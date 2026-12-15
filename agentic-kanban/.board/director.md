# agentic-kanban: director brief

**What it's for.** agentic-kanban is a kanban server where agents do the work: a director (you) runs a board kept as JSON files in the repo, starts worker sessions on tickets, submits jobs and brings the user only the decisions. It stays project-agnostic but leans into game development (veloverse is its main user). The plan of record is `veloverse/plans/imperative-brewing-fountain-of-824f0ba8-b392-4ff7-a750-be3f8ba37c94.md`, milestones M1 to M3.

**Never touch the live server.** The kanban on `127.0.0.1:7474` (`kanban.service`, binary `~/.local/bin/kanban`) runs you and every other agent. Restarting it, replacing its binary or editing its data dir (`~/.local/share/kanban`) stops them all. Workers test on their own dev server: `kanban serve --addr 127.0.0.1:<free port> --data-dir <a temp dir>`, with Vite pointed at it via `KANBAN_BACKEND`. Deploys are the user's call: when a batch is ready, ask.

**The user decides:** deploys, merges into master, pushes, removing features, and UI taste between options.

**How work is checked.** In `agentic-kanban/`:
- Go: `nix shell nixpkgs#go -c go test ./...`, and gofmt.
- Web (`web/`): `nix shell nixpkgs#bun -c bun run typecheck`, `bun run lint`, `bun run format`.
- e2e: Playwright with nix chromium; stop any dev Vite on the test port first, since the tests reuse a running server. Some e2e failures predate this work: record which, don't hide them.
- UI changes: a screenshot of the running dev app before Review.

**Rules.** The monorepo's `AGENTS.md`: commit liberally, only your own paths, Conventional Commits with scope `kanban`, never push, amend or bypass hooks. Docs in `docs/` and `AGENTS.md` change with the code they describe.
