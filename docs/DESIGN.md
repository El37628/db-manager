# DESIGN.md — DB Manager Design System

**Visual direction:** Precision Engineering Workspace ("Cockpit Dense", high-clarity light & dark themes, zero visual clutter, zero decorative marketing chrome).

---

## 1. Three-Layer OKLCH Color System

All colors are defined in `web/src/styles/tokens.css` using OKLCH (`oklch(L C H)`) and mapped into Tailwind CSS v4 via `@theme inline`. Components reference semantic tokens only.

- **Single neutral ramp:** Cool Slate (`H = 255°`) — avoids pure `#000000` and pure `#FFFFFF` harshness.
- **Single accent ramp:** Precision Cobalt (`H = 242°`) — reserved for primary actions, active navigation/tab indicators, and keyboard focus rings.
- **Status ramps (all >= 15° apart from `242°` accent and each other):**
  - Success / Healthy: Emerald (`H = 152°`)
  - Warning / Caution: Amber (`H = 72°`)
  - Danger / Error / Write Alert: Crimson (`H = 25°`)
- **Theme switch:** `.dark` class on `<html>` (`document.documentElement`), paired with `.theme-switching` transition suppression during toggle.

### 1.1 Primitive Tokens

| Primitive | OKLCH Value | Intended Tier Use |
|---|---|---|
| `--slate-0` | `oklch(0.995 0.002 255)` | Light elevated card surface / crisp text on solid accent |
| `--slate-50` | `oklch(0.980 0.004 255)` | Light page canvas |
| `--slate-100` | `oklch(0.955 0.006 255)` | Light sidebar / inset well surface |
| `--slate-200` | `oklch(0.915 0.009 255)` | Light hover / subtle fill |
| `--slate-300` | `oklch(0.840 0.012 255)` | Light structural divider / dark secondary text |
| `--slate-350` | `oklch(0.755 0.013 255)` | Dark muted helper text |
| `--slate-400` | `oklch(0.690 0.014 255)` | Dark strong input border / muted dark icon |
| `--slate-500` | `oklch(0.550 0.015 255)` | Light strong input border / muted light icon |
| `--slate-550` | `oklch(0.475 0.015 255)` | Light muted helper text |
| `--slate-600` | `oklch(0.425 0.015 255)` | Light secondary text |
| `--slate-700` | `oklch(0.320 0.014 255)` | Dark structural divider / hover fill |
| `--slate-800` | `oklch(0.240 0.013 255)` | Dark elevated card surface |
| `--slate-850` | `oklch(0.200 0.012 255)` | Dark sidebar / inset well surface |
| `--slate-900` | `oklch(0.165 0.011 255)` | Dark page canvas |
| `--slate-950` | `oklch(0.130 0.010 255)` | Light primary ink |
| `--cobalt-100` | `oklch(0.935 0.030 242)` | Light accent subtle tint |
| `--cobalt-300` | `oklch(0.775 0.110 242)` | Dark accent text & focus ring |
| `--cobalt-500` | `oklch(0.530 0.122 242)` | Dark solid accent hover / ring |
| `--cobalt-600` | `oklch(0.460 0.105 242)` | Solid primary accent fill (light & dark with white ink) / light focus ring |
| `--cobalt-700` | `oklch(0.405 0.092 242)` | Light solid accent hover |
| `--cobalt-900` | `oklch(0.265 0.060 242)` | Dark accent subtle tint |
| `--emerald-100` | `oklch(0.940 0.036 152)` | Light success badge fill |
| `--emerald-300` | `oklch(0.800 0.120 152)` | Dark success text & icon |
| `--emerald-800` | `oklch(0.395 0.095 152)` | Light success text & icon |
| `--emerald-900` | `oklch(0.255 0.055 152)` | Dark success badge fill |
| `--amber-100` | `oklch(0.945 0.040 72)` | Light warning badge fill |
| `--amber-300` | `oklch(0.820 0.120 72)` | Dark warning text & icon |
| `--amber-800` | `oklch(0.405 0.085 72)` | Light warning text & icon |
| `--amber-900` | `oklch(0.270 0.052 72)` | Dark warning badge fill |
| `--crimson-100` | `oklch(0.940 0.030 25)` | Light danger badge fill |
| `--crimson-300` | `oklch(0.775 0.115 25)` | Dark danger text & icon |
| `--crimson-600` | `oklch(0.480 0.165 25)` | Solid danger button fill |
| `--crimson-700` | `oklch(0.425 0.145 25)` | Light danger text & solid hover |
| `--crimson-800` | `oklch(0.395 0.135 25)` | Light danger text on badge |
| `--crimson-900` | `oklch(0.260 0.065 25)` | Dark danger badge fill |

### 1.2 Semantic Token Mapping (`:root` vs `.dark`)

| Semantic Token | Light (`:root`) | Dark (`.dark`) | Role |
|---|---|---|---|
| `--bg-canvas` | `--slate-50` | `--slate-900` | Main viewport ground |
| `--bg-sidebar` | `--slate-100` | `--slate-850` | Explorer sidebar & secondary chrome |
| `--bg-surface` | `--slate-0` | `--slate-800` | Cards, panels, drawers, topbar |
| `--bg-subtle` | `--slate-100` | `--slate-850` | Muted inset panels & code wells |
| `--bg-hover` | `--slate-200` | `--slate-700` | Interactive neutral hover background |
| `--text-primary` | `--slate-950` | `--slate-50` | Primary prose, headings, cell data |
| `--text-secondary` | `--slate-600` | `--slate-300` | Labels, metadata, descriptions |
| `--text-muted` | `--slate-550` | `--slate-350` | Secondary hints, inactive icons |
| `--border-subtle` | `--slate-300` | `--slate-700` | Dividers, cell hairlines, structural frames |
| `--border-strong` | `--slate-500` | `--slate-400` | Input borders, outlined buttons (>= 3:1 target) |
| `--accent-solid` | `--cobalt-600` | `--cobalt-600` | Primary filled CTA & active indicator |
| `--accent-solid-hover` | `--cobalt-700` | `--cobalt-500` | Primary CTA hover |
| `--accent-on-solid` | `--slate-0` | `--slate-0` | Ink on solid accent |
| `--accent-subtle` | `--cobalt-100` | `--cobalt-900` | Active nav item & info badge background |
| `--accent-text` | `--cobalt-700` | `--cobalt-300` | Accent text & inline links |
| `--focus-ring` | `--cobalt-600` | `--cobalt-300` | `:focus-visible` `2px` outline |
| `--status-success-*` | `emerald-100/800` | `emerald-900/300` | Healthy readiness & read-only safe cue |
| `--status-warning-*` | `amber-100/800` | `amber-900/300` | Deferred phase / advisory state |
| `--status-danger-*` | `crimson-100/800/600` | `crimson-900/300/600` | Errors & destructive actions |

Verified in Phase 1 validation using IEC 61966-2-1 linear sRGB calculation across all 35 primitive tokens: `0` out-of-gamut tokens, `5.14:1`–`18.99:1` across all 23 text pairs (WCAG 1.4.3 AA `>= 4.5:1`), and `4.78:1`–`8.18:1` across all 4 input boundary and focus ring pairs (WCAG 1.4.11 AA `>= 3.0:1`).

---

## 2. Typography Architecture

- **Primary UI family:** `'IBM Plex Sans', system-ui, -apple-system, sans-serif` (self-hosted `@fontsource/ibm-plex-sans` weights `400`, `500`, `600`).
- **Monospace / SQL / Data family:** `'JetBrains Mono', ui-monospace, SFMono-Regular, monospace` (self-hosted `@fontsource/jetbrains-mono` weights `400`, `500`, `600`).
- **Root rules:** `antialiased` applied once on `html`; `overflow-x: clip` on `html, body`; `scroll-padding-block-start: 3.5rem` matching the `48px` sticky top bar.
- **Type scale (in `rem`, unitless line-heights):**

| Role | Size | Weight | Line-height | Tracking | Extra |
|---|---|---|---|---|---|
| Page title (`h1`) | `1.375rem` (`22px`) | `600` | `1.25` | `-0.015em` | `text-wrap: balance` |
| Section heading (`h2`) | `1rem` (`16px`) | `600` | `1.3` | `-0.01em` | `text-wrap: balance` |
| Card / group heading (`h3`) | `0.875rem` (`14px`) | `600` | `1.35` | `0` | — |
| Body copy | `0.875rem` (`14px`) | `400` | `1.55` | `0` | `text-wrap: pretty`, max `68ch` |
| Dense UI / nav / badge | `0.8125rem` (`13px`) | `500` | `1.4` | `0` | — |
| Technical metadata / code | `0.75rem` (`12px`) | `400`–`500` | `1.45` | `0` | `tabular-nums`, `JetBrains Mono` |
| Text inputs | `1rem` (`< sm`) / `0.875rem` (`>= sm`) | `400` | `1.5` | `0` | Prevents iOS mobile zoom |

---

## 3. Spacing, Density, Radii & Elevation

- **Spacing grid:** Base `4px` (`0.25rem`). Related items use `8px` (`gap-2`); distinct groups separate by `16px`–`24px` (`gap-4` / `gap-6`, `>= 2×` inner gap).
- **Density modes (user setting):**
  - `comfortable` (default): standard workspace padding (`p-4`/`p-6`), button height `36px` (`h-9`), nav row `36px`.
  - `compact`: tighter shell padding (`p-3`/`p-4`), nav row `32px`, table/list rows `32px`.
  - Mobile touch inputs/buttons maintain accessible hit targets (`min-h-9` / `>= 36px`, icon buttons `36px×36px` desktop and `40px×40px` narrow).
- **Concentric border radii:**
  - Card container: `rounded-lg` (`8px`) with `p-4` (`16px`), inner badges/controls `rounded-md` (`6px`) or `rounded` (`4px`); tight nested wells (`p-1` / `4px`) step outer `rounded-lg` (`10px`) -> inner `rounded-md` (`6px`).
- **Elevation vs borders:**
  - Inline workspace cards use `1px` `--border-subtle` structural borders without heavy drop shadows.
  - Floating drawers/menus/overlays use layered shadow (`--shadow-overlay`) + `border: 1px solid transparent` (preserving forced-colors outline) + `overscroll-behavior: contain`.

---

## 4. Motion & Interaction Rules

- **Explicit properties only:** `transition-[background-color,border-color,color,transform]` or `transition-opacity`. Never `transition-all`.
- **High-frequency controls:** Tabs, sidebar links, and rows switch cleanly within `150ms ease-out` or instantly.
- **Button press:** `:not(:disabled):active` scales to `0.96` (`150ms ease-out`). Disabled controls never scale.
- **Theme switch suppression:** Toggling `.dark` applies `.theme-switching` for one frame so surfaces repaint instantaneously without color smear.
- **Reduced motion:** `@media (prefers-reduced-motion: reduce)` removes translation/scale/spin transitions and keeps opacity transitions minimal.

---

## 5. Layout Skeleton & Breakpoints

- **Desktop (`>= 1024px`, `lg`):** Fixed `48px` top header + collapsible `260px` left Explorer sidebar + `minmax(0, 1fr)` workspace column containing multi-tab strip and `<main>`.
- **Tablet & Mobile (`< 1024px`):** Sidebar collapses out of the main grid into an accessible modal slide-over drawer (`role="dialog"`, `aria-modal="true"`, Escape to close, focus trapped & restored to menu button). Zero horizontal overflow down to `320px`.

---

## 6. Copy Voice & Component State Matrix

- **Voice:** Technical, concise, calm, sentence case.
- **Buttons:** Start with verbs (`Open connections`, `Refresh status`, `Switch to dark theme`, `Reset layout`).
- **Status indicators:** Always combine color + Lucide icon (`1.5px` stroke) + explicit label (`Healthy`, `Unavailable`, `Read-only mode`, `Phase 1 shell`).
- **States:** Every data-driven or feature view explicitly implements `Loading` (skeleton/status), `Empty` (purpose + single next action), `Ready`, and `Error` (cause + actionable retry).
