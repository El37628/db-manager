export type SqlTokenKind =
  | "keyword"
  | "function"
  | "string"
  | "number"
  | "ident"
  | "comment"
  | "operator"
  | "plain";

export interface SqlToken {
  kind: SqlTokenKind;
  text: string;
}

export interface SqlCompletionMetadata {
  schemas: string[];
  tables: string[];
  columns: Array<{ table: string; name: string; type: string }>;
}

export interface SqlCodeEditorHandle {
  getSelectedText: () => string;
}

export interface SqlCodeEditorProps {
  value: string;
  onChange: (value: string) => void;
  onExecuteShortcut: () => void;
  completionData: SqlCompletionMetadata;
  ariaLabel?: string;
}

export const MYSQL_KEYWORDS: readonly string[] = [
  "ALL",
  "AND",
  "AS",
  "ASC",
  "BETWEEN",
  "BY",
  "CASE",
  "CHECK",
  "COLUMNS",
  "CONSTRAINT",
  "CROSS",
  "CURRENT_DATE",
  "CURRENT_TIME",
  "CURRENT_TIMESTAMP",
  "DATABASES",
  "DEFAULT",
  "DESC",
  "DESCRIBE",
  "DISTINCT",
  "ELSE",
  "END",
  "ENGINE",
  "ENGINES",
  "ESCAPE",
  "EXISTS",
  "EXPLAIN",
  "FALSE",
  "FIELDS",
  "FIRST",
  "FOLLOWING",
  "FOR",
  "FROM",
  "FULL",
  "GROUP",
  "HAVING",
  "IN",
  "INDEX",
  "INDEXES",
  "INNER",
  "INTERSECT",
  "INTERVAL",
  "IS",
  "JOIN",
  "KEYS",
  "LAST",
  "LEFT",
  "LIKE",
  "LIMIT",
  "NATURAL",
  "NOT",
  "NULL",
  "NULLS",
  "OFFSET",
  "ON",
  "OR",
  "ORDER",
  "OUTER",
  "OVER",
  "PARTITION",
  "PRECEDING",
  "PROCESSLIST",
  "RECURSIVE",
  "REGEXP",
  "RIGHT",
  "RLIKE",
  "ROW",
  "ROWS",
  "SCHEMA",
  "SCHEMAS",
  "SELECT",
  "SEPARATED",
  "SESSION",
  "SHOW",
  "SOME",
  "STATUS",
  "STRAIGHT_JOIN",
  "TABLE",
  "TABLES",
  "THEN",
  "TRIGGERS",
  "TRUE",
  "UNBOUNDED",
  "UNION",
  "UNIQUE",
  "UNKNOWN",
  "USE",
  "USING",
  "VALUES",
  "VARIABLES",
  "VIEW",
  "WARNINGS",
  "WHEN",
  "WHERE",
  "WINDOW",
  "WITH",
  "XOR",
];

export const MYSQL_FUNCTIONS: readonly string[] = [
  "ABS",
  "AVG",
  "BIN",
  "BIT_LENGTH",
  "CAST",
  "CEIL",
  "CEILING",
  "CHAR_LENGTH",
  "COALESCE",
  "CONCAT",
  "CONCAT_WS",
  "CONNECTION_ID",
  "CONVERT",
  "COUNT",
  "CURDATE",
  "CURTIME",
  "DATABASE",
  "DATE",
  "DATE_ADD",
  "DATE_FORMAT",
  "DATE_SUB",
  "DATEDIFF",
  "DAY",
  "DENSE_RANK",
  "EXTRACT",
  "FLOOR",
  "FORMAT",
  "FROM_UNIXTIME",
  "GREATEST",
  "GROUP_CONCAT",
  "HEX",
  "IF",
  "IFNULL",
  "INSTR",
  "JSON_ARRAY",
  "JSON_EXTRACT",
  "JSON_LENGTH",
  "JSON_OBJECT",
  "JSON_UNQUOTE",
  "LAG",
  "LEAD",
  "LEAST",
  "LEFT",
  "LENGTH",
  "LOCATE",
  "LOWER",
  "LPAD",
  "LTRIM",
  "MAX",
  "MD5",
  "MIN",
  "MOD",
  "MONTH",
  "NOW",
  "NULLIF",
  "OCTET_LENGTH",
  "POW",
  "POWER",
  "RANK",
  "REPLACE",
  "REVERSE",
  "RIGHT",
  "ROUND",
  "ROW_NUMBER",
  "RPAD",
  "RTRIM",
  "SCHEMA",
  "SHA2",
  "SLEEP",
  "STDDEV",
  "SUBSTR",
  "SUBSTRING",
  "SUM",
  "TIME",
  "TIMESTAMPDIFF",
  "TRIM",
  "TRUNCATE",
  "UNHEX",
  "UNIX_TIMESTAMP",
  "UPPER",
  "USER",
  "UTC_DATE",
  "UTC_TIMESTAMP",
  "UUID",
  "VERSION",
  "YEAR",
];

const KEYWORD_SET = new Set<string>(MYSQL_KEYWORDS);
const FUNCTION_SET = new Set<string>(MYSQL_FUNCTIONS);

function isWhitespace(ch: string): boolean {
  return ch === " " || ch === "\t" || ch === "\r" || ch === "\n";
}

function isIdentStart(ch: string): boolean {
  const code = ch.charCodeAt(0);
  return (
    (code >= 65 && code <= 90) || // A-Z
    (code >= 97 && code <= 122) || // a-z
    code === 95 || // _
    code === 36 || // $
    code === 64 // @
  );
}

function isIdentPart(ch: string): boolean {
  const code = ch.charCodeAt(0);
  return (
    isIdentStart(ch) ||
    (code >= 48 && code <= 57) // 0-9
  );
}

function isDigit(ch: string): boolean {
  const code = ch.charCodeAt(0);
  return code >= 48 && code <= 57;
}

function isHexDigit(ch: string): boolean {
  const code = ch.charCodeAt(0);
  return (
    (code >= 48 && code <= 57) ||
    (code >= 65 && code <= 70) ||
    (code >= 97 && code <= 102)
  );
}

function pushToken(out: SqlToken[], kind: SqlTokenKind, text: string): void {
  if (!text) {
    return;
  }
  const prev = out[out.length - 1];
  if (prev && prev.kind === kind && (kind === "plain" || kind === "operator")) {
    prev.text += text;
    return;
  }
  out.push({ kind, text });
}

/**
 * Single-pass MySQL / MariaDB lexical tokenizer for CSP-safe JSX highlighting.
 * Preserves exact input characters: tokens.map((t) => t.text).join("") === sql.
 */
export function tokenizeSql(sql: string): SqlToken[] {
  const tokens: SqlToken[] = [];
  const len = sql.length;
  let i = 0;

  while (i < len) {
    const ch = sql[i]!;

    // Whitespace
    if (isWhitespace(ch)) {
      const start = i;
      i += 1;
      while (i < len && isWhitespace(sql[i]!)) {
        i += 1;
      }
      pushToken(tokens, "plain", sql.slice(start, i));
      continue;
    }

    // Hash line comment (# ...)
    if (ch === "#") {
      const start = i;
      i += 1;
      while (i < len && sql[i] !== "\n" && sql[i] !== "\r") {
        i += 1;
      }
      pushToken(tokens, "comment", sql.slice(start, i));
      continue;
    }

    // Dash line comment (-- followed by whitespace or EOF per MySQL rules)
    if (
      ch === "-" &&
      i + 1 < len &&
      sql[i + 1] === "-" &&
      (i + 2 === len || isWhitespace(sql[i + 2]!))
    ) {
      const start = i;
      i += 2;
      while (i < len && sql[i] !== "\n" && sql[i] !== "\r") {
        i += 1;
      }
      pushToken(tokens, "comment", sql.slice(start, i));
      continue;
    }

    // Block comment (/* ... */ including /*! ... */)
    if (ch === "/" && i + 1 < len && sql[i + 1] === "*") {
      const start = i;
      i += 2;
      while (i < len) {
        if (sql[i] === "*" && i + 1 < len && sql[i + 1] === "/") {
          i += 2;
          break;
        }
        i += 1;
      }
      pushToken(tokens, "comment", sql.slice(start, i));
      continue;
    }

    // Quoted strings ('...' or "...")
    if (ch === "'" || ch === '"') {
      const quote = ch;
      const start = i;
      i += 1;
      while (i < len) {
        const cur = sql[i]!;
        if (cur === "\\") {
          i += i + 1 < len ? 2 : 1;
          continue;
        }
        if (cur === quote) {
          if (i + 1 < len && sql[i + 1] === quote) {
            i += 2;
            continue;
          }
          i += 1;
          break;
        }
        i += 1;
      }
      pushToken(tokens, "string", sql.slice(start, i));
      continue;
    }

    // Backtick-quoted identifier (`...`)
    if (ch === "`") {
      const start = i;
      i += 1;
      while (i < len) {
        if (sql[i] === "`") {
          if (i + 1 < len && sql[i + 1] === "`") {
            i += 2;
            continue;
          }
          i += 1;
          break;
        }
        i += 1;
      }
      pushToken(tokens, "ident", sql.slice(start, i));
      continue;
    }

    // Numeric literal (0x... hex or decimal / float / scientific notation)
    if (isDigit(ch) || (ch === "." && i + 1 < len && isDigit(sql[i + 1]!))) {
      const start = i;
      if (ch === "0" && i + 2 < len && (sql[i + 1] === "x" || sql[i + 1] === "X") && isHexDigit(sql[i + 2]!)) {
        i += 2;
        while (i < len && isHexDigit(sql[i]!)) {
          i += 1;
        }
      } else {
        while (i < len && isDigit(sql[i]!)) {
          i += 1;
        }
        if (i < len && sql[i] === ".") {
          i += 1;
          while (i < len && isDigit(sql[i]!)) {
            i += 1;
          }
        }
        if (i < len && (sql[i] === "e" || sql[i] === "E")) {
          const expIdx = i;
          i += 1;
          if (i < len && (sql[i] === "+" || sql[i] === "-")) {
            i += 1;
          }
          if (i < len && isDigit(sql[i]!)) {
            while (i < len && isDigit(sql[i]!)) {
              i += 1;
            }
          } else {
            i = expIdx;
          }
        }
      }
      pushToken(tokens, "number", sql.slice(start, i));
      continue;
    }

    // Identifiers, keywords, and functions
    if (isIdentStart(ch)) {
      const start = i;
      i += 1;
      while (i < len && isIdentPart(sql[i]!)) {
        i += 1;
      }
      const raw = sql.slice(start, i);
      const upper = raw.toUpperCase();
      let look = i;
      while (look < len && (sql[look] === " " || sql[look] === "\t")) {
        look += 1;
      }
      const followedByParen = look < len && sql[look] === "(";
      let kind: SqlTokenKind = "ident";
      if (raw.startsWith("@")) {
        kind = "ident";
      } else if (FUNCTION_SET.has(upper) && (followedByParen || !KEYWORD_SET.has(upper))) {
        kind = "function";
      } else if (KEYWORD_SET.has(upper)) {
        kind = "keyword";
      } else if (followedByParen) {
        kind = "function";
      }
      pushToken(tokens, kind, raw);
      continue;
    }

    // Punctuation & operators
    pushToken(tokens, "operator", ch);
    i += 1;
  }

  return tokens;
}
