import * as React from "react";
import {
  MYSQL_FUNCTIONS,
  MYSQL_KEYWORDS,
  tokenizeSql,
  type SqlCodeEditorHandle,
  type SqlCodeEditorProps,
  type SqlCompletionMetadata,
  type SqlTokenKind,
} from "@/features/editor/sql-highlighter";
import { cn } from "@/lib/utils";

interface CompletionCandidate {
  label: string;
  insertText: string;
  category: "schema" | "table" | "column" | "function" | "keyword";
  detail: string;
}

const TOKEN_CLASS: Record<SqlTokenKind, string> = {
  keyword: "sql-tok-keyword",
  function: "sql-tok-function",
  string: "sql-tok-string",
  number: "sql-tok-number",
  ident: "sql-tok-ident",
  comment: "sql-tok-comment",
  operator: "sql-tok-operator",
  plain: "",
};

const MAX_COMPLETION_ITEMS = 24;

function buildCandidates(completionData: SqlCompletionMetadata): CompletionCandidate[] {
  const seen = new Set<string>();
  const out: CompletionCandidate[] = [];

  const push = (item: CompletionCandidate) => {
    const key = `${item.category}:${item.label.toLowerCase()}:${item.detail.toLowerCase()}`;
    if (seen.has(key)) {
      return;
    }
    seen.add(key);
    out.push(item);
  };

  for (const s of completionData.schemas) {
    push({ label: s, insertText: s, category: "schema", detail: "Schema" });
  }
  for (const t of completionData.tables) {
    push({ label: t, insertText: t, category: "table", detail: "Table" });
  }
  for (const c of completionData.columns) {
    push({
      label: c.name,
      insertText: c.name,
      category: "column",
      detail: `${c.table} (${c.type})`,
    });
  }
  for (const fn of MYSQL_FUNCTIONS) {
    push({ label: fn, insertText: `${fn}()`, category: "function", detail: "Function" });
  }
  for (const kw of MYSQL_KEYWORDS) {
    push({ label: kw, insertText: kw, category: "keyword", detail: "Keyword" });
  }
  return out;
}

function getWordSpanBeforeCaret(
  value: string,
  caretPos: number,
): { start: number; end: number; prefix: string } {
  let start = caretPos;
  while (start > 0 && /[A-Za-z0-9_$]/.test(value[start - 1]!)) {
    start -= 1;
  }
  return {
    start,
    end: caretPos,
    prefix: value.slice(start, caretPos),
  };
}

function filterCandidates(
  candidates: CompletionCandidate[],
  prefix: string,
): CompletionCandidate[] {
  const lower = prefix.toLowerCase();
  if (!lower) {
    return candidates.slice(0, MAX_COMPLETION_ITEMS);
  }
  const startsWith: CompletionCandidate[] = [];
  const contains: CompletionCandidate[] = [];
  for (const item of candidates) {
    const itemLower = item.label.toLowerCase();
    if (itemLower.startsWith(lower)) {
      startsWith.push(item);
    } else if (itemLower.includes(lower)) {
      contains.push(item);
    }
  }
  return [...startsWith, ...contains].slice(0, MAX_COMPLETION_ITEMS);
}

export const SqlCodeEditorImpl = React.forwardRef<SqlCodeEditorHandle, SqlCodeEditorProps>(
  function SqlCodeEditorImpl(
    { value, onChange, onExecuteShortcut, completionData, ariaLabel = "SQL query editor" },
    ref,
  ) {
    const textareaRef = React.useRef<HTMLTextAreaElement | null>(null);
    const highlightRef = React.useRef<HTMLPreElement | null>(null);
    const gutterRef = React.useRef<HTMLDivElement | null>(null);
    const pendingSelectionRef = React.useRef<{ start: number; end: number } | null>(null);

    const listboxId = React.useId();
    const [completionsOpen, setCompletionsOpen] = React.useState(false);
    const [caretPos, setCaretPos] = React.useState(0);
    const [activeIndex, setActiveIndex] = React.useState(0);

    React.useImperativeHandle(
      ref,
      () => ({
        getSelectedText: () => {
          const ta = textareaRef.current;
          if (!ta) {
            return "";
          }
          const start = ta.selectionStart ?? 0;
          const end = ta.selectionEnd ?? 0;
          return end > start ? ta.value.slice(start, end).trim() : "";
        },
      }),
      [],
    );

    React.useLayoutEffect(() => {
      const pending = pendingSelectionRef.current;
      const ta = textareaRef.current;
      if (pending && ta) {
        ta.focus();
        ta.setSelectionRange(pending.start, pending.end);
        pendingSelectionRef.current = null;
      }
    }, [value]);

    const tokens = React.useMemo(() => tokenizeSql(value), [value]);
    const lineCount = React.useMemo(() => {
      let count = 1;
      for (let i = 0; i < value.length; i += 1) {
        if (value[i] === "\n") {
          count += 1;
        }
      }
      return count;
    }, [value]);

    const lineNumbers = React.useMemo(
      () => Array.from({ length: lineCount }, (_, idx) => idx + 1),
      [lineCount],
    );

    const allCandidates = React.useMemo(() => buildCandidates(completionData), [completionData]);
    const wordSpan = React.useMemo(
      () => getWordSpanBeforeCaret(value, caretPos),
      [value, caretPos],
    );
    const filteredSuggestions = React.useMemo(
      () => (completionsOpen ? filterCandidates(allCandidates, wordSpan.prefix) : []),
      [completionsOpen, allCandidates, wordSpan.prefix],
    );

    const boundedActiveIndex =
      filteredSuggestions.length > 0
        ? Math.min(activeIndex, filteredSuggestions.length - 1)
        : 0;
    const activeSuggestion = filteredSuggestions[boundedActiveIndex] ?? null;

    const syncScroll = () => {
      const ta = textareaRef.current;
      if (!ta) {
        return;
      }
      if (highlightRef.current) {
        highlightRef.current.scrollTop = ta.scrollTop;
        highlightRef.current.scrollLeft = ta.scrollLeft;
      }
      if (gutterRef.current) {
        gutterRef.current.scrollTop = ta.scrollTop;
      }
    };

    const applyCompletion = (candidate: CompletionCandidate) => {
      const ta = textareaRef.current;
      const pos = ta ? (ta.selectionStart ?? value.length) : caretPos;
      const span = getWordSpanBeforeCaret(value, pos);
      const nextValue =
        value.slice(0, span.start) + candidate.insertText + value.slice(span.end);
      const nextCursor = candidate.insertText.endsWith("()")
        ? span.start + candidate.insertText.length - 1
        : span.start + candidate.insertText.length;

      pendingSelectionRef.current = { start: nextCursor, end: nextCursor };
      setCaretPos(nextCursor);
      setCompletionsOpen(false);
      setActiveIndex(0);
      onChange(nextValue);
    };

    const handleChange = (e: React.ChangeEvent<HTMLTextAreaElement>) => {
      const nextVal = e.target.value;
      const nextPos = e.target.selectionStart ?? nextVal.length;
      setCaretPos(nextPos);
      if (completionsOpen) {
        setActiveIndex(0);
      }
      onChange(nextVal);
    };

    const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
      if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
        e.preventDefault();
        setCompletionsOpen(false);
        onExecuteShortcut();
        return;
      }

      if (e.ctrlKey && !e.altKey && !e.metaKey && (e.code === "Space" || e.key === " ")) {
        e.preventDefault();
        const ta = textareaRef.current;
        setCaretPos(ta ? (ta.selectionStart ?? value.length) : value.length);
        setActiveIndex(0);
        setCompletionsOpen(true);
        return;
      }

      if (completionsOpen) {
        if (e.key === "Escape") {
          e.preventDefault();
          setCompletionsOpen(false);
          return;
        }
        if (e.key === "ArrowDown" && filteredSuggestions.length > 0) {
          e.preventDefault();
          setActiveIndex((prev) => (prev + 1) % filteredSuggestions.length);
          return;
        }
        if (e.key === "ArrowUp" && filteredSuggestions.length > 0) {
          e.preventDefault();
          setActiveIndex((prev) =>
            prev <= 0 ? filteredSuggestions.length - 1 : prev - 1,
          );
          return;
        }
        if ((e.key === "Enter" || e.key === "Tab") && activeSuggestion) {
          e.preventDefault();
          applyCompletion(activeSuggestion);
          return;
        }
      }

      if (e.key === "Tab" && !e.shiftKey && !e.ctrlKey && !e.metaKey) {
        e.preventDefault();
        const ta = textareaRef.current;
        if (!ta) {
          return;
        }
        const start = ta.selectionStart ?? value.length;
        const end = ta.selectionEnd ?? value.length;
        const nextValue = `${value.slice(0, start)}  ${value.slice(end)}`;
        const nextCursor = start + 2;
        pendingSelectionRef.current = { start: nextCursor, end: nextCursor };
        setCaretPos(nextCursor);
        onChange(nextValue);
      }
    };

    const getOptionId = (index: number) => `${listboxId}-opt-${index}`;

    return (
      <div
        data-testid="sql-code-editor"
        className="relative flex w-full min-w-0 flex-col overflow-hidden rounded-lg border border-line bg-surface transition-[border-color,box-shadow] duration-150 ease-out focus-within:border-focus focus-within:ring-2 focus-within:ring-focus"
      >
        <div className="relative flex h-56 w-full min-w-0">
          <div
            ref={gutterRef}
            aria-hidden="true"
            className="sql-editor-gutter w-11 shrink-0 overflow-hidden border-e border-line bg-subtle text-end text-base text-ink-muted sm:text-[0.8125rem]"
          >
            {lineNumbers.map((n) => (
              <div key={n}>{n}</div>
            ))}
          </div>

          <div className="relative flex-1 min-w-0 overflow-hidden bg-surface">
            <pre
              ref={highlightRef}
              aria-hidden="true"
              className="sql-editor-layer sql-editor-underlay pointer-events-none absolute inset-0 h-full w-full overflow-hidden text-base text-ink sm:text-[0.8125rem]"
            >
              {tokens.map((tok, idx) =>
                tok.kind === "plain" ? (
                  <React.Fragment key={idx}>{tok.text}</React.Fragment>
                ) : (
                  <span key={idx} className={TOKEN_CLASS[tok.kind]}>
                    {tok.text}
                  </span>
                ),
              )}
              {"\n "}
            </pre>

            <textarea
              ref={textareaRef}
              aria-label={ariaLabel}
              aria-autocomplete="list"
              aria-expanded={completionsOpen}
              aria-controls={completionsOpen ? listboxId : undefined}
              aria-activedescendant={
                completionsOpen && activeSuggestion
                  ? getOptionId(boundedActiveIndex)
                  : undefined
              }
              value={value}
              onChange={handleChange}
              onScroll={syncScroll}
              onKeyDown={handleKeyDown}
              onClick={(e) => setCaretPos(e.currentTarget.selectionStart ?? 0)}
              wrap="off"
              spellCheck={false}
              autoCapitalize="off"
              autoCorrect="off"
              autoComplete="off"
              className="sql-editor-layer sql-editor-input relative z-10 h-full w-full overflow-auto text-base sm:text-[0.8125rem] focus-visible:outline-none"
            />
          </div>
        </div>

        {completionsOpen ? (
          <div
            id={listboxId}
            role="listbox"
            aria-label="SQL completions"
            className="overlay-elevation overscroll-contain-panel absolute inset-x-3 bottom-8 z-20 max-h-40 overflow-y-auto rounded-md border border-line bg-surface p-1"
          >
            {filteredSuggestions.length === 0 ? (
              <p className="px-2 py-1.5 text-xs text-ink-muted">
                No matching schema, table, column, or SQL keyword suggestions.
              </p>
            ) : (
              filteredSuggestions.map((item, idx) => {
                const selected = idx === boundedActiveIndex;
                return (
                  <button
                    key={`${item.category}-${item.label}-${item.detail}`}
                    id={getOptionId(idx)}
                    type="button"
                    role="option"
                    aria-selected={selected}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => applyCompletion(item)}
                    className={cn(
                      "flex min-h-7 w-full items-center justify-between gap-2 rounded px-2 py-1.5 text-start text-xs transition-[background-color,color] duration-150 ease-out",
                      selected
                        ? "bg-accent-tint text-accent-fg"
                        : "text-ink hover:bg-hover",
                    )}
                  >
                    <span className="truncate font-mono">{item.label}</span>
                    <span className="shrink-0 font-mono text-[0.6875rem] text-ink-muted">
                      {item.detail}
                    </span>
                  </button>
                );
              })
            )}
          </div>
        ) : null}

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line bg-subtle px-3 py-1 text-[0.6875rem] text-ink-muted">
          <span>MySQL / MariaDB SQL</span>
          <span className="font-mono">Ctrl+Enter run · Ctrl+Space suggest</span>
        </div>
      </div>
    );
  },
);
