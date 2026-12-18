# Rendering markdown tables and inline code in the RESEARCH tab without new dependencies

## Question
How should the native Linux client's **RESEARCH** tab render GFM-style markdown tables and inline code (`` `like this` ``) without adding new Cargo dependencies? Scope: the GTK4 document renderer in `native/linux`, its dependency and lint policy, and how the result should fit the flat-black Studio aesthetic. Three realistic options were compared: (a) constrain report writers to structured lists instead of tables, (b) hand-roll table and inline-code layout in the existing styled-text GTK4 view, and (c) adopt an existing markdown parser crate that fits a strict-dependency, unsafe-free setup.

## Context
### Current RESEARCH renderer
The renderer lives in `native/linux/src/ui/research.rs` (about 700 lines including tests). It is a small, self-contained markdown subset parser and a set of `gtk4::Label` widgets inside a vertical `gtk4::Box` (`body_box`).

- `MarkdownBlock` (`research.rs:28-42`) supports `Heading`, `Paragraph`, `ListItem`, `Code` (fenced blocks only), `Quote`, and `Rule`.
- `parse_markdown` (`research.rs:142-225`) is line-based, with no inline pass at all. Backticks are left literal: the existing test at `research.rs:687-695` explicitly expects ``plain `code` `` to become the paragraph text `"plain `code`"`. Emphasis (`*`, `**`), links, and tables are also not interpreted; a pipe table currently becomes one joined paragraph of raw `|` rows.
- `append_markdown_block` (`research.rs:374-417`) maps each block to a `gtk4::Label` via `text_label` (`research.rs:362-372`), which sets `wrap(true)`, `wrap_mode(WordChar)`, `selectable(true)`, and a CSS class per block type. Only `Rule` is a non-label widget (a 1px `Box`).
- The document sits in a `gtk4::ScrolledWindow` with `hscrollbar_policy(PolicyType::Never)` (`research.rs:339-344`). There is no horizontal-scroll escape hatch, so wide tables must wrap or fit the available width.
- The renderer is cached by `ResearchDocKey` and re-rendered only when the selected report changes (`research.rs:571-603`). Rendering happens on the GTK main thread; report bodies are small markdown files (`.board/research/<slug>.md`).

The same report files are also consumed by the web client, whose `web/package.json` already depends on `react-markdown` (`^10.1.0`). Reports are a shared, durable artifact written by the researcher staff agent per `.board/researcher.md`, not a native-only format. Changing writer guidance to avoid pipe tables would therefore make native rendering diverge from the web rendering of existing and future reports.

### Dependency and safety policy
`native/linux/Cargo.toml` lists a deliberately small direct dependency set: `dirs`, `futures-util`, `gtk4 0.9` (`v4_14`), `libadwaita 0.7` (`v1_6`), `reqwest 0.12`, `serde`, `serde_json`, `tokio 1`, `tokio-tungstenite 0.26`, `toml 0.8`, `url 2`, and `vte4 0.8`. There is no markdown crate today (verified in `Cargo.lock`; `pulldown-cmark`, `comrak`, and `markdown` are absent). The lint block is strict:

```toml
[lints.rust]
unsafe_code = "forbid"

[lints.clippy]
unwrap_used = "deny"
expect_used = "deny"
dbg_macro = "deny"
todo = "deny"
unimplemented = "deny"
```

The crate forbids `unsafe` in its own code, and tests deny `unwrap`/`expect`. The native flake (`native/linux/flake.nix`) builds with `rustPlatform.buildRustPackage` and `cargoLock.lockFile = ./Cargo.lock`; adding a crate would update `Cargo.lock` and pull the new crate(s) into the Nix build (no separate fixed-output hash for Rust deps, but a larger vendored closure). `gtk4` already re-exports `pango` and `glib`, so label markup and attributes need no new dependency.

### Flat-black Studio aesthetic
`native/linux/src/studio.css` and `theme.rs` define the look:

- Window and panes: `#000000`; content padding `24px 28px`; no border radius or box shadows anywhere (`.studio-root * { border-radius: 0; box-shadow: none; }`).
- Surfaces: `#0b0b0b` panels (`research-code`, `insights-section`, `studio-code-block`) with `1px solid #262626` borders; hover `#111111`; rule/separator `#262626`.
- Text: primary `#ffffff`, body `#d4d4d8` (15px for paragraphs/list items), dim `#a1a1aa` (13px for code blocks), headings white 600 weight at 20/17/15px.
- Accent: `@studio_accent` (default sky `#7dd3fc`), used sparingly for selection and focus, not for body chrome.
- Typography: everything is IBM Plex Mono (or the user's chosen terminal font propagated as UI font), so "monospace" is already the default; inline code needs differentiation through size/color/background, not just a font-family switch.
- Existing research CSS is at `studio.css:1290-1378`: `.research-paragraph`, `.research-list-item`, `.research-code`, `.research-quote`, `.research-rule`.

## Options compared

### (a) Constrain report writers to structured lists instead of tables
**What it is:** Update the researcher brief and docs to ban pipe tables (and possibly backticks), requiring reports to express comparisons as headed bullet lists or definition-style paragraphs that the existing parser already renders. No renderer changes.

**Pros:**
- Zero code, zero dependency, zero build risk.
- Reports stay readable in the current native renderer immediately.
- Lists already render well and wrap cleanly in the narrow pane.

**Cons:**
- Fights the shared format: reports are also viewed in the web client with `react-markdown`, where tables and inline code render natively. Writers must degrade the web experience to accommodate one client.
- Existing reports and any human-written `.board/research/*.md` files still contain tables/backticks; the native renderer would keep showing raw `| --- |` noise, so the defect is not actually fixed for current files.
- Inline code is still displayed with literal backticks; grammar like `` `cargo test` `` looks broken even outside tables.
- Constraint is unenforced and easy to regress when an agent writes a report.

**Effort / risk:** Very low effort (brief/doc edit only). High product risk: brittle convention, cross-client inconsistency, no improvement for existing reports.

### (b) Hand-rolled inline code and table layout in the existing GTK4 view
**What it is:** Keep the dependency-free `research.rs` parser and widget builder, and extend both in two small increments:

1. **Inline code (and safe inline styling).** Add an inline tokenizer for backtick spans (supporting single/multiple backtick delimiters and escaped backticks) that produces a list of spans (`Text(String)` / `Code(String)`). Render a paragraph/list/heading/quote as a `gtk4::Label` with Pango markup via `set_markup`: escape all raw text first (`glib::markup_escape_text` / manual `& < >` escaping), then wrap code spans in something like `<span font_family="IBM Plex Mono" foreground="#e4e4e7" background="#161616">…</span>`. `Gtk.Label.set_markup` and Pango `<span>` support `font_family`, `foreground`, and `background`, so this stays in the existing label widget. Note Pango background has no padding/border, so the inline "chip" is a slightly lighter flat background and color shift rather than a padded pill — consistent with the square, flat Studio look. Optionally add guarded `**bold**`/`*italic*` spans in the same tokenizer, but keep it to backticks first.

2. **Tables.** Extend `MarkdownBlock` with `Table { alignments: Vec<Align>, headers: Vec<Vec<InlineSpan>>, rows: Vec<Vec<Vec<InlineSpan>>> }`. In `parse_markdown`, detect a table when a paragraph/line is followed by a delimiter row (`| --- | :---: | ---: |`): split cells on unescaped `|` (respecting `\|` and pipes inside backtick spans), trim cells, strip optional leading/trailing pipes, pad short rows and ignore extra cells to the header width, and parse each cell with the same inline tokenizer. Malformed delimiter rows fall back to the existing paragraph behavior so unknown syntax stays robust. Render with a `gtk4::Grid` (or a `gtk4::Box` of row `Box`es if per-row CSS is simpler; `Grid` gives aligned columns): header cells use a `research-table-head` class (dim `#a1a1aa` or white 600 weight, 13-14px), body cells use `research-table-cell` (13-14px, `#d4d4d8`, wrap `WordChar`, `hexpand`), alignment maps to `halign`/`xalign` (`Start`/`Center`/`End`). Use `column-spacing(1)` / `row-spacing(1)` over a `#262626` grid background, or 1px cell borders, to get the same hairline separators as `.research-list` without CSS complexities. Because the document scroller forbids horizontal scroll, cells must expand/wrap; cap very wide tables naturally by letting columns share width, and keep cell padding around `6px 8px`. Add `research-table*` rules to `studio.css` using existing tokens (`#000000`, `#0b0b0b`, `#262626`, `#d4d4d8`, `#a1a1aa`), square corners, no shadow.

**Pros:**
- No new dependencies; complies with the current `Cargo.toml` policy directly and keeps `Cargo.lock`, the Nix build closure, and `unsafe_code = "forbid"` untouched.
- Full control over the flat-black look: exact colors, hairline borders, square cells, wrap behavior in the narrow `hscrollbar_policy(Never)` pane, and selectable labels.
- Reports stay standard GFM, so web and native show the same structure.
- Inline code can land in hours and immediately improves every existing report; tables are isolated to the parser enum plus one renderer arm.
- Pure functions (`parse_markdown`, inline tokenizer, table cell splitter) are easy to unit test under the existing `research.rs` test module without GTK or new test deps.
- Fits the codebase's existing style: `research.rs` already hand-parses a robust markdown subset, and tests document that unknown syntax degrades to paragraphs.

**Cons:**
- We own edge cases for a subset of GFM tables: escaped pipes, code spans containing pipes, ragged rows, alignment markers, empty cells. This is manageable if scoped to single-line cells (no block elements inside cells) and tested.
- The renderer will not suddenly support full markdown (links, images, nested emphasis, footnotes, HTML). That is acceptable for these report templates.
- GTK `Grid` sizing with wrapped labels can need a small amount of iteration (natural width vs. available width) to avoid a single long cell forcing the grid wide; testing with a real report screenshot is needed.
- Pango markup requires strict escaping of every text span to avoid broken markup or injection from report content.

**Effort / risk:** Roughly **0.5 day for inline code** (tokenizer + markup rendering + tests + a CSS tweak) and **1–1.5 days for tables** (block parser + cell/alignment parsing + Grid renderer + CSS + tests + headless screenshot check), so about **1.5–2 days total**. Risk is low-to-moderate, concentrated in GTK width/wrap behavior and table parsing edge cases; both are contained in one file plus CSS and have no build/dependency risk.

### (c) Adopt an existing markdown-rendering crate
**What it is:** Replace the hand parser in `research.rs` with a mature Rust markdown parser and adapt its event stream or AST to `MarkdownBlock` / GTK widgets.

Candidates that fit an unsafe-free Rust setup:

- **`pulldown-cmark` (0.13.6, MIT):** CommonMark pull parser with event iterator; GFM tables via `Options::ENABLE_TABLES`. README states pure Rust with no `unsafe` blocks except the opt-in `simd` feature, which we would not enable. With `default-features = false` it drops the CLI/HTML defaults; direct deps are small (`bitflags`, `memchr`, `unicase`; several are already in this lock via other crates). Requires Rust 1.71.1+. Its event model (`Start(Table)`, `Start(TableCell)`, `Code`, `Text`, etc.) maps naturally to a block builder.
- **`markdown` (markdown-rs, 1.0, MIT):** CommonMark/GFM parser producing an mdast AST; 100% safe Rust, `#![no_std]` + `alloc`, very small dependency closure (itself plus `unicode-id`). Adds an AST dependency and another API to learn; more capable than needed, slightly heavier than pulldown-cmark.
- **`comrak` (1.x, BSD-2-Clause):** Full GFM parser/formatter with AST and plugins. Excellent GFM compatibility (670/670 GFM tests), but substantially heavier: `lib.rs` lists ~47K SLoC and ~9–15MB compiled dependency footprint with extras (`bon`, `caseless`, `memchr-n`, `phf`, `rustc-hash`, `smallvec`, `typed-arena`, etc.), Rust 1.89+, and its HTML renderer is irrelevant to a GTK view. Overkill for a research-report pane.

**Pros:**
- Correct CommonMark parsing for free (emphasis, links, nested structures, tables, code spans) and community-maintained edge-case handling.
- `pulldown-cmark` in particular is small, fast, pure Rust by default, and its event iterators are a good fit for building `MarkdownBlock`s.

**Cons:**
- Violates the explicit "without adding new dependencies" constraint, changes `Cargo.lock`, and expands the Nix Rust vendor closure. Even a small crate adds supply-chain/review surface to a client with an 11-crate direct manifest.
- A markdown parser only solves **parsing**; the GTK rendering work for tables (Grid layout, wrapping, hairline borders, flat-black CSS) and inline spans (Pango markup/attributes) is still required. So most of option (b)'s effort remains, plus a parser rewrite of the existing 80-line subset parser and its tests.
- Version/API churn: markdown crates are pre-1.0 in pulldown-cmark's case and have frequent minor releases; comrak's MSRV and dependency tree are heavier than the rest of this client.
- The current parser's deliberate robust subset behavior (unknown syntax becomes paragraphs, unclosed fences render as code) would need to be preserved, either through configuration or a custom event consumer; GFM features like raw HTML must remain disabled/unrendered.

**Effort / risk:** **1–2 days** for pulldown-cmark/markdown-rs adaptation plus table/inline UI work (similar total time to (b) once the UI is accounted for), **2–3 days** for comrak due to API/dependency weight and MSRV. Main risk is dependency-policy/build churn and rewriting a working parser for marginal benefit now; no code risk to existing behavior if done behind tests, but the dependency constraint is a hard mismatch.

## Recommendation
**Choose option (b): extend the existing dependency-free renderer in `native/linux/src/ui/research.rs` by hand, in two increments — inline code first, then GFM pipe tables.**

Why:
- The task's constraint is no new dependencies, and `Cargo.toml` otherwise has a tight, audited direct dependency list with `unsafe_code = "forbid"`. Option (b) keeps `Cargo.lock`, the Nix build closure, and the lint posture unchanged. Option (c) adds supply-chain/build surface for parsing we can cover with a small subset parser, while leaving all the hard UI work (tables that fit a `hscrollbar_policy(Never)` pane, flat-black styling) unchanged.
- Option (a) is the cheapest edit but leaves current reports broken, degrades the web client's rendering (`react-markdown` already supports tables/inline code), and relies on an unenforced writer convention.
- The existing renderer is already a label-based, block-oriented subset parser built to "render unknown syntax as paragraphs," so adding `Table` + inline spans is a natural extension rather than an architectural change. Pure parser helpers are easy to unit-test in the existing `research.rs` test module, and the visual design can use the exact existing tokens (`#000000`, `#0b0b0b`, `#262626`, `#d4d4d8`, `#a1a1aa`, `@studio_accent`, square corners, no shadows).

**What to do next:**
1. Add an inline-span tokenizer for backtick code spans and render labels with escaped Pango markup (`set_markup`) using a monospace-family span with subtle flat background/foreground (`#161616` / `#e4e4e7`). Keep list/heading/etc. text behavior unchanged for plain text. Update the test that currently asserts backticks stay literal, and add escaping tests (`<`, `&`, unmatched backticks).
2. Add `MarkdownBlock::Table` and a delimiter-row detector to `parse_markdown`; parse headers, alignments, rows, escaped pipes, and cells via the inline tokenizer. Render with a `gtk4::Grid` of selectable, wrapping labels using new `.research-table*` CSS (1px `#262626` separators via grid spacing/background, `#0b0b0b` header, `#d4d4d8` body). Test ragged rows, alignment, pipes in code spans, and fallback on malformed delimiter rows.
3. Verify on a real report containing a 3–4 column comparison table in a headless screenshot (`native/linux/README.md` screenshot recipe) at typical window widths to confirm no overflow and readable wrapping.
4. Update `native/linux/README.md`'s RESEARCH bullet to mention tables and inline code. No dependency, config, API, or web changes are needed.

If the report format later expands to full markdown (links, images, nested emphasis) and hand-parsing becomes a maintenance burden, `pulldown-cmark` with `default-features = false` and `ENABLE_TABLES` is the best crate to revisit because it is pure Rust by default, small, and event-based; that would be a separate, explicit dependency-policy decision.

## Sources
- [pulldown-cmark GitHub README](https://github.com/pulldown-cmark/pulldown-cmark): CommonMark pull parser; pure Rust with no unsafe blocks except opt-in SIMD; optional GFM tables/task lists/strikethrough; MSRV 1.71.1.
- [pulldown-cmark on crates.io](https://crates.io/crates/pulldown-cmark): version/metadata (0.13.6, MIT, ~12K SLoC) and feature flags (`default-features = false`, `html`, `simd`).
- [pulldown-cmark docs.rs](https://docs.rs/pulldown-cmark): event iterator API and options for enabling extensions such as tables.
- [markdown-rs GitHub](https://github.com/wooorm/markdown-rs): CommonMark/GFM parser with mdast AST; 100% safe Rust, small dependency closure.
- [comrak on crates.io](https://crates.io/crates/comrak) and [comrak on lib.rs](https://lib.rs/crates/comrak): GFM compatibility, Rust 1.89+ requirement, ~47K SLoC / ~9–15MB dependency footprint.
- [Gtk.Grid documentation](https://docs.gtk.org/gtk4/class.Grid.html): grid layout, `column-homogeneous`, column/row spacing, CSS node.
- [Gtk.Label.set_markup](https://docs.gtk.org/gtk4/method.Label.set_markup.html) and [Pango markup](https://docs.gtk.org/Pango/pango_markup.html): inline styled text in labels, `<span>` attributes for `font_family`, `foreground`, and `background`, and the requirement to XML-escape external text.
- [Comrak tables extension docs](https://comrak.ee/extensions/table.html): GFM pipe-table syntax, delimiter rows, alignment, and escaped-pipe rules used to scope the hand-rolled parser.
