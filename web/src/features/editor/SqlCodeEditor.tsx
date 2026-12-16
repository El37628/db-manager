import * as React from "react";
import { LoadingState } from "@/components/ui/state-panel";
import type {
  SqlCodeEditorHandle,
  SqlCodeEditorProps,
} from "@/features/editor/sql-highlighter";

const LazySqlCodeEditorImpl = React.lazy(() =>
  import("@/features/editor/SqlCodeEditorImpl").then((m) => ({
    default: m.SqlCodeEditorImpl,
  })),
);

export const SqlCodeEditor = React.forwardRef<SqlCodeEditorHandle, SqlCodeEditorProps>(
  function SqlCodeEditor(props, ref) {
    return (
      <React.Suspense
        fallback={<LoadingState label="Loading SQL editor…" />}
      >
        <LazySqlCodeEditorImpl ref={ref} {...props} />
      </React.Suspense>
    );
  },
);
