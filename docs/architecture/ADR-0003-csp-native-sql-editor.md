# ADR-0003: CSP-Native Lazy SQL Code Editor

- **Status:** Accepted (Phase 4)
- **Date:** 2026-12-17
- **Context:** `AGENTS.md` §3 mandates a strict Content Security Policy on all HTTP responses (`default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'`) with zero `'unsafe-inline'` or `'unsafe-eval'`.
- **Problem Observed:** During Phase 4 headless Chromium verification under production strict CSP headers, `monaco-editor@0.58.0` triggered `style-src-elem` / `style-src-attr` blocks and rendered unusable visual overlaps (`01-sql-desktop-light.png` showed line 2 stacked atop line 1 at `top: 0px` with missing syntax colors). Direct source inspection of `web/node_modules/monaco-editor/esm/vs/editor/browser/` confirmed `monaco-editor` dynamically injects `<style>` elements (`domStylesheets.js`) and serializes inline `style="..."` HTML strings into `innerHTML` across 20+ core modules (`viewLine.js`, `viewOverlays.js`, `lineNumbers.js`, `selections.js`, `currentLineHighlight.js`, etc.). CodeMirror 6 shares an analogous dependency (`style-mod` dynamic stylesheet injection and inline style attributes). Because CSP nonces do not permit `style="..."` attributes without `'unsafe-inline'`, third-party editors relying on runtime inline styles cannot render reliably without weakening CSP.

## Decision

1. **Preserve Strict CSP:** Keep `style-src 'self'` intact with zero `'unsafe-inline'`, zero `'unsafe-eval'`, and zero style hash/nonce relaxation.
2. **Replace Monaco with a Lazy CSP-Native MySQL/MariaDB SQL Editor:**
   - Uninstall `monaco-editor` and implement `SqlCodeEditor` (`web/src/features/editor/SqlCodeEditor.tsx`) as a `React.lazy` wrapper loading `SqlCodeEditorImpl` (`web/src/features/editor/SqlCodeEditorImpl.tsx`) strictly on demand when `/sql` opens.
   - Use a deterministic single-pass MySQL/MariaDB lexical scanner (`tokenizeSql` in `web/src/features/editor/sql-highlighter.ts`) guaranteeing exact character preservation (`tokens.map(t => t.text).join("") === sql`) rendered strictly via escaped React JSX `<span>` nodes (`.sql-tok-*` classes in `web/src/index.css` referencing calibrated semantic OKLCH CSS tokens from `web/src/styles/tokens.css`).
   - Pair the scroll-synced line-number gutter and syntax underlay `<pre aria-hidden="true">` with a native `<textarea aria-label="SQL query editor">` overlay (`font-variant-ligatures: none`, `tab-size: 2`), supporting exact native `selectionStart..selectionEnd` execution (`Run selection`), `Ctrl/Cmd+Enter` execution, `Tab` indentation, and a bounded `Ctrl+Space` completion listbox backed exclusively by already-cached schema/table/column metadata.

## Consequences

- Zero `style-src-elem` or `style-src-attr` CSP violations in production Chromium builds without adding `unsafe-inline`.
- Identical semantic color palette and WCAG contrast across light and dark modes (`.dark`) with zero literal colors or inline `style={{` attributes.
- Eliminates ~3.5 MiB of Monaco worker/runtime assets from the embedded `go:embed` SPA binary and removes `jsdom` mock branches because `<textarea>` runs identically in Chromium and Vitest.
- Trade-off: Very advanced code-folding or LSP diagnostics are excluded from V1 in favor of deterministic strict-CSP compliance and minimal footprint; multi-line editing, selection execution, syntax highlighting, line numbers, keyboard navigation, and bounded schema autocomplete remain supported.
