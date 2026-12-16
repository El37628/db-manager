# AGENTS.md — DB Manager Engineering, Security & UI Governance

This document binds every contributor and coding agent (Codex, Antigravity, or human maintainer) working in this repository.

---

## 1. Mandatory Implementation & End-of-Phase Validation Workflow

**Testing and fixing take place ONLY at the end of each phase. This rule overrides any default iterative test-and-fix workflow.**

For every phase in `database-manager-implementation-plan.md`, execute this exact sequence:

1. Read the phase specification, existing architecture, and completed phase reports in `docs/PHASE_STATUS.md`.
2. Implement all features in that phase in the listed order. Author unit/integration/E2E tests and fixtures during implementation, **do not execute them yet**.
3. Once implementation of the entire phase is complete, enter the **end-of-phase validation window**.
4. Run the relevant build, formatting, typecheck, lint, unit, integration, end-to-end, security, and performance checks specified for the phase, plus regression checks for completed phases.
5. Fix all failures and defects discovered during the validation window, re-run affected checks, and re-run the full phase gate until every required check passes. Keep fixes scoped to the phase and avoid unrelated refactors.
6. Update `docs/PHASE_STATUS.md` with implemented scope, commands executed, measured results, defects fixed, unresolved issues, and completion state. Only then mark the phase `Passed` and commit.

### Agent Restrictions

- Do not run tests, smoke checks, validation builds, linters, typechecks, benchmarks, browser verification, or automated security scans between individual implementation tasks.
- Do not interrupt implementation to perform discretionary debugging or fix unrelated defects. Record suspected defects in the phase log and resolve them during the end-of-phase validation window.
- Normal source editing, reading documentation, static reasoning, and required setup/dependency installation (`go mod tidy`, `npm install`) are allowed during implementation. Avoid validation commands disguised as setup.
- Never declare checks passed if they were not executed. Record missing infrastructure or permissions as `Blocked`.
- Do not defer known critical issues to a later phase to mark a phase complete.
- Use disposable synthetic databases only for integration tests, migrations, destructive operations, and load tests. Never run validation against live production data.
- Each phase must remain independently buildable and reviewable. Unfinished features stay disabled or unexposed, never published as partially secured endpoints.
- Commit locally after each passing phase gate. Do not push or publish unless explicitly instructed.

---

## 2. Installed UI Skills Contract

Every frontend component, stylesheet, layout, copy string, and interactive flow MUST satisfy all installed UI skills below and conform to `docs/DESIGN.md`:

### 2.1 Color System (`better-colors`)
- **Three-layer token architecture:** Primitive tokens (`--slate-*`, `--cobalt-*`, `--emerald-*`, `--amber-*`, `--crimson-*`) -> Semantic tokens (`--bg-canvas`, `--bg-surface`, `--text-primary`, `--border-subtle`, `--accent-solid`, etc.) -> Component/Tailwind `@theme` mappings.
- **Zero literal colors in components:** Never write hex, `rgb()`, or raw `oklch()` literals inside React components or feature stylesheets; reference semantic tokens exclusively.
- **Disciplined ramps:** One neutral ramp (`slate`, hue `255°`), one primary accent ramp (`cobalt`, hue `242°`), and only status ramps actually rendered (`emerald` `152°`, `amber` `72°`, `crimson` `25°`). Keep >= 15° OKLCH hue separation between accent and every status ramp.
- **Single theme switching mechanism:** Use `.dark` on `document.documentElement` exclusively (never duplicate `@media (prefers-color-scheme)` token overrides that conflict with manual switching).
- **One primary emphasis:** Fill at most one primary action per view using `--accent-solid`; keep peer actions neutral.
- **Measured contrast:** Meet WCAG 1.4.3 (>= 4.5:1 body/UI text, >= 3:1 large text) and 1.4.11 (>= 3:1 non-text UI component boundaries and focus indicators) in both light and dark modes.

### 2.2 Typography (`better-typography`)
- **Self-hosted faces only:** Bundle `@fontsource/ibm-plex-sans` (400, 500, 600) and `@fontsource/jetbrains-mono` (400, 500, 600). Zero external font CDNs.
- **Weights & sizes:** Never use weight < 400 below `18px`. Express `font-size` in `rem`; use unitless `line-height` (`1.2–1.3` headings, `1.5–1.6` body, >= `1.4` for wrapping multi-line copy).
- **Tabular numbers:** Set `font-variant-numeric: tabular-nums` on counters, durations, row counts, status metrics, and numeric table columns.
- **Wrapping & measure:** Use `text-wrap: balance` on headings, `text-wrap: pretty` on descriptions/prose (60–75ch max measure), `overflow-wrap: break-word` for long IDs/strings, `text-align: start` across UI.
- **Mobile inputs & root smoothing:** Keep inputs >= `16px` on small screens (`text-base sm:text-sm`) to prevent iOS Safari zoom. Apply `-webkit-font-smoothing: antialiased` and `-moz-osx-font-smoothing: grayscale` once on root.
- **Punctuation & bidi:** Use real typographic characters (`…`, `—`, `–`) in prose, keep straight quotes in SQL/code, preserve selectable text by default, and wrap mixed-direction DB strings/identifiers in `<bdi>` when needed.

### 2.3 Layout & Responsive Structure (`better-layout`, `viewport-audit`)
- **Space before lines:** Group related controls with spacing (>= 2× internal gap between distinct groups) before adding divider lines.
- **Logical CSS properties:** Prefer `ms-*`, `me-*`, `ps-*`, `pe-*`, `inset-inline-*`, and `text-start` over physical left/right.
- **DOM order = visual order:** Never reorder primary navigation or actions via `order`, `row-reverse`, or arbitrary grid placement.
- **Safe flex/grid shrinking:** Apply `min-w-0` on flex children holding text/tables, `minmax(0, 1fr)` on grid tracks, and `shrink-0` on icons and fixed-size buttons.
- **Viewport discipline:** Use `w-full` and `h-dvh` (never `100vw` or `100vh`), `overflow-x: clip` on `html` and `body`, `scroll-padding-block-start` matching sticky header height, and `min-h-*` rather than fixed heights on text containers.
- **Responsive floor:** Every route must remain usable without horizontal overflow from `320px` mobile to `1440px+` desktop and at `200%` zoom.

### 2.4 Surfaces, Icons & UI Polish (`better-ui`)
- **Concentric radii:** When nested surfaces share a uniform inset, `outer-radius = inner-radius + padding + border`.
- **Elevation vs structure:** Use layered `box-shadow` for elevated overlays/cards paired with `border: 1px solid transparent` (or real borders) so forced-colors mode preserves boundaries. Keep structural borders on dividers, inputs, and table cells.
- **Pointer-aware hover & scroll containment:** Rely on Tailwind v4 `hover:` (which compiles under `@media (hover: hover)`). Add `overscroll-behavior: contain` on scrollable sidebars, drawers, dialogs, and popovers.
- **Consistent iconography:** Use Lucide React exclusively with `1.5px` stroke (`strokeWidth={1.5}`) and `currentColor`. Never use emojis as structural UI icons.

### 2.5 Accessibility (`better-accessibility`)
- **WCAG 2.2 Level AA baseline:** Native `<button>` for actions and `<a href>` for links (never `<div onClick>`).
- **Focus management:** Visible `:focus-visible` ring (>= 3:1 contrast) on every interactive element; never `outline: none` without a verified custom indicator. Move focus into open drawers/dialogs (`role="dialog"`, `aria-modal="true"`, Escape to close) and restore focus to the trigger on close. Update `document.title` and focus `<main>` on route changes.
- **Hit targets:** Keep interactive targets >= 24×24px (aim for 36–40px desktop, 44px mobile touch) with non-overlapping hit areas.
- **Forms & errors:** Pair every input with `<label htmlFor>`, descriptive `name`, appropriate `type`/`inputmode`/`autocomplete`, never block paste, validate on submit (never disable submit for validation), set `aria-invalid` + `aria-describedby`.
- **Accessible names & status:** Icon-only buttons require verb-first `aria-label`. Never convey status by color alone — pair color with icon and text label.
- **Landmarks & live regions:** Include a "Skip to main content" link as the first focusable element, one `<main>` landmark, descending heading levels (`h1` -> `h2` -> `h3`), and a pre-mounted empty `role="status" aria-live="polite"` announcer.

### 2.6 Interface Copy (`better-writing`)
- **Voice:** Calm, technical, plain, sentence case throughout. Address the user directly ("you").
- **Actionable labels & errors:** Verb-first buttons (`Open connections`, `Switch theme`), descriptive links (`Go to connections`, never `Click here`), error text explaining what failed and what to do next (no `Oops`, `Something went wrong`, `!`, `Please`, or `successfully`).
- **Empty states:** State what the area is for, why it is empty, and offer one clear next action.
- **Confirmations:** Never use `Are you sure?` or `Yes`/`No`; name the exact target object and use verb+object actions. Use `Intl.DateTimeFormat` and `Intl.NumberFormat` for dates/numbers.

### 2.7 Motion (`better-motion`)
- **Minimal, purposeful motion:** High-frequency transitions (hover, tab switch, keystrokes) are instant or <= `150ms` on explicit properties (`transition-[background-color,border-color,color,transform]`), **never `transition-all`**.
- **Press feedback:** Enabled buttons scale to `0.96` (`enabled:active:scale-[0.96]`, `150ms ease-out`); disabled buttons never scale.
- **Exits & reduced motion:** Exits run shorter (`150ms`) than enters (`250ms`–`350ms`). Suppress all transitions briefly during light/dark theme swap (`.theme-switching`). Wrap movement/scale/blur transitions behind `@media (prefers-reduced-motion: reduce)` fallbacks.

### 2.8 Component & Anti-Slop Discipline (`shadcn-ui`, `ui-styling`, `design-system`, `taste-design`, `hallmark`, `ui-ux-pro-max`, `better-interface`)
- Copy-owned shadcn-style primitives in `web/src/components/ui/` using `cva` and `cn()`. No duplicate UI libraries.
- Never use AI purple/blue neon gradients, pure `#000000`, card-inside-card nesting, invented metrics/placeholders, or decorative tracked all-caps eyebrows.
- At every end-of-phase gate, verify rendered screens in a real browser across `320px`, `768px`, and `1440px` in both light and dark themes plus full keyboard traversal.

---

## 3. Mandatory Secure Coding Rules (`mandatory-secure-web-skills`)

- **SQL & Input Safety:** Parameterized queries (`?` placeholders) exclusively for all SQLite and future target DB operations. Never concatenate untrusted inputs into SQL or paths.
- **Path Containment:** Resolve state/spool paths cleanly and enforce trailing-separator boundary checks (`cleanBase + string(filepath.Separator)`).
- **Security Headers & Strict CSP:** Enforce `default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'` (zero `unsafe-inline` / `unsafe-eval`), `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Permissions-Policy: camera=(), microphone=(), geolocation=()`, and `Cache-Control: no-store` on `/api/*`.
- **Frontend Safety:** Rely on React JSX auto-escaping. Never use `dangerouslySetInnerHTML`, `innerHTML`, `outerHTML`, `document.write`, `eval`, or native `alert()`/`confirm()`/`prompt()`. Never store auth tokens in `localStorage`/`sessionStorage` (use server-side sessions with `__Host-` `HttpOnly`, `Secure`, `SameSite` cookies + CSRF in Phase 2).
- **Logging & Errors:** Redact secrets (`password`, `token`, `secret`, `cookie`, `dsn`, `master_key`, `authorization`) in `log/slog`. Never expose raw SQL errors or stack traces to API callers.
- **Testing Boundaries:** Test servers MUST bind to `127.0.0.1` (`127.0.0.1:0` or `httptest`), never `0.0.0.0`.
- **Deferred Controls:** Mark any security boundary deferred to a later phase explicitly with `// TODO(security): ...`.
