export interface HealthResponse {
  status: "ok";
  phase: number;
  version: string;
}

export interface ReadinessResponse {
  status: "ready";
  storage: "ok";
}

export interface UserView {
  id: string;
  username: string;
  display_name: string;
  role: "admin" | "operator" | "viewer";
  is_active: boolean;
  created_at: string;
}

export interface AuthStatusResponse {
  bootstrapped: boolean;
}

export interface AuthSessionResponse {
  user: UserView;
  csrf_token?: string;
}

export interface ConnectionProfileView {
  id: string;
  name: string;
  dialect: "mysql" | "mariadb";
  host: string;
  port: number;
  default_database: string;
  tls_mode: "verify_full" | "verify_ca" | "preferred";
  ssl_ca_path: string;
  username: string;
  has_saved_password: boolean;
  read_only: boolean;
  is_production: boolean;
  created_at: string;
  updated_at: string;
}

export interface ConnectionDiagnostic {
  status: string;
  dialect: "mysql" | "mariadb";
  version: string;
  latency_ms: number;
  capabilities: {
    Dialect: string;
    Version: string;
    SupportsMaxExecutionTime: boolean;
    SupportsKillQuery: boolean;
    SupportsEstimatedRowCount: boolean;
    SupportsTransactionalDDL: boolean;
  };
}

export interface SchemaInfo {
  name: string;
  default_charset: string;
  default_collation: string;
}

export interface TableSummary {
  name: string;
  type: string;
  engine: string;
  estimated_rows: number | null;
  row_count_exact: boolean;
  data_bytes: number;
  index_bytes: number;
  collation: string;
  comment: string;
}

export interface ColumnInfo {
  ordinal: number;
  name: string;
  column_type: string;
  data_type: string;
  nullable: boolean;
  default_value: string | null;
  key: string;
  extra: string;
  collation: string;
  comment: string;
}

export interface IndexInfo {
  name: string;
  is_primary: boolean;
  is_unique: boolean;
  index_type: string;
  columns: string[];
}

export interface ForeignKeyInfo {
  name: string;
  columns: string[];
  referenced_schema: string;
  referenced_table: string;
  referenced_columns: string[];
  update_rule: string;
  delete_rule: string;
}

export interface TableMetadata {
  schema: string;
  table: TableSummary;
  columns: ColumnInfo[];
  indexes: IndexInfo[];
  foreign_keys: ForeignKeyInfo[];
}

export type FilterOperator =
  | "eq"
  | "neq"
  | "lt"
  | "lte"
  | "gt"
  | "gte"
  | "contains"
  | "starts_with"
  | "is_null"
  | "is_not_null"
  | "in";

export interface FilterCondition {
  column: string;
  operator: FilterOperator;
  value: string;
  values?: string[];
}

export interface SortSpec {
  column: string;
  direction: "asc" | "desc";
}

export interface BrowsePageRequest {
  schema: string;
  table: string;
  page_size?: number;
  sort?: SortSpec[];
  filters?: FilterCondition[];
  cursor?: string;
  direction?: "next" | "prev";
  columns?: string[];
}

export interface ColumnDescriptor {
  ordinal: number;
  name: string;
  column_type: string;
  data_type: string;
  nullable: boolean;
  is_primary_key: boolean;
  is_binary: boolean;
  is_numeric: boolean;
  sortable: boolean;
  filterable: boolean;
}

export interface CellPayload {
  is_null: boolean;
  is_binary: boolean;
  truncated: boolean;
  text?: string;
  binary_base64?: string;
  byte_length: number;
}

export interface RowPayload {
  cells: CellPayload[];
  row_key?: Record<string, string>;
}

export interface PaginationInfo {
  strategy: "keyset" | "offset";
  next_cursor?: string;
  prev_cursor?: string;
  has_next: boolean;
  has_prev: boolean;
  page_size: number;
  offset: number;
  max_offset: number;
  keyset_supported: boolean;
  sort_indexed: boolean;
  key_columns: string[];
  warning?: string;
}

export interface BrowsePageResponse {
  schema: string;
  table: string;
  columns: ColumnDescriptor[];
  rows: RowPayload[];
  pagination: PaginationInfo;
  estimated_rows: number | null;
  row_count_exact: boolean;
  payload_truncated: boolean;
  payload_bytes: number;
  duration_ms: number;
  capabilities: ConnectionDiagnostic["capabilities"];
}

export interface BrowseCellRequest {
  schema: string;
  table: string;
  column: string;
  row_key: Record<string, string>;
}

export interface BrowseCellResponse {
  column: string;
  cell: CellPayload;
  max_bytes: number;
}

export interface BrowseCountRequest {
  schema: string;
  table: string;
  mode: "estimated" | "exact";
  filters?: FilterCondition[];
}

export interface BrowseCountResponse {
  schema: string;
  table: string;
  mode: "estimated" | "exact";
  count: number | null;
  exact: boolean;
  duration_ms: number;
}

export interface ApiErrorDetail {
  code: string;
  message: string;
  request_id: string;
}

export class ApiClientError extends Error {
  readonly status: number;
  readonly code: string;
  readonly requestId: string;

  constructor(status: number, code: string, message: string, requestId = "") {
    super(message);
    this.name = "ApiClientError";
    this.status = status;
    this.code = code;
    this.requestId = requestId;
  }
}

let inMemoryCSRFToken = "";

export function resetCSRFToken(): void {
  inMemoryCSRFToken = "";
}

function readCSRFCookie(): string {
  if (typeof document === "undefined") {
    return "";
  }
  const pairs = document.cookie.split(";");
  for (const part of pairs) {
    const trimmed = part.trim();
    if (trimmed.startsWith("__Host-dbm_csrf=")) {
      return decodeURIComponent(trimmed.slice("__Host-dbm_csrf=".length));
    }
    if (trimmed.startsWith("dbm_csrf=")) {
      return decodeURIComponent(trimmed.slice("dbm_csrf=".length));
    }
  }
  return "";
}

async function ensureCSRFToken(signal?: AbortSignal): Promise<string> {
  const fromCookie = readCSRFCookie();
  if (fromCookie) {
    inMemoryCSRFToken = fromCookie;
    return fromCookie;
  }
  if (inMemoryCSRFToken) {
    return inMemoryCSRFToken;
  }
  const res = await requestJSON<{ csrf_token: string }>("/api/v1/auth/csrf", { method: "GET", signal });
  inMemoryCSRFToken = res.csrf_token;
  return inMemoryCSRFToken;
}

async function requestJSON<T>(
  url: string,
  options?: { method?: string; body?: unknown; signal?: AbortSignal },
): Promise<T> {
  const method = options?.method ?? "GET";
  const headers: Record<string, string> = {
    Accept: "application/json",
  };

  if (method !== "GET" && method !== "HEAD") {
    headers["Content-Type"] = "application/json";
    headers["X-CSRF-Token"] = await ensureCSRFToken(options?.signal);
  }

  const response = await fetch(url, {
    method,
    headers,
    body: options?.body !== undefined ? JSON.stringify(options.body) : undefined,
    credentials: "same-origin",
    signal: options?.signal,
  });

  const contentType = response.headers.get("content-type") ?? "";
  const isJSON = contentType.includes("application/json");

  if (!response.ok) {
    if (isJSON) {
      const payload = (await response.json()) as { error?: Partial<ApiErrorDetail> };
      const errDetail = payload.error;
      throw new ApiClientError(
        response.status,
        errDetail?.code ?? "http_error",
        errDetail?.message ?? `Request failed with status ${response.status}`,
        errDetail?.request_id ?? response.headers.get("X-Request-ID") ?? "",
      );
    }
    throw new ApiClientError(
      response.status,
      "http_error",
      `Request failed with status ${response.status}`,
      response.headers.get("X-Request-ID") ?? "",
    );
  }

  const data = (await response.json()) as T;
  if (data && typeof data === "object" && "csrf_token" in data) {
    const tok = (data as { csrf_token?: unknown }).csrf_token;
    if (typeof tok === "string" && tok !== "") {
      inMemoryCSRFToken = tok;
    }
  }
  return data;
}

export function fetchHealth(signal?: AbortSignal): Promise<HealthResponse> {
  return requestJSON<HealthResponse>("/api/v1/health", { signal });
}

export function fetchReadiness(signal?: AbortSignal): Promise<ReadinessResponse> {
  return requestJSON<ReadinessResponse>("/api/v1/ready", { signal });
}

export function fetchAuthStatus(signal?: AbortSignal): Promise<AuthStatusResponse> {
  return requestJSON<AuthStatusResponse>("/api/v1/auth/status", { signal });
}

export function fetchCurrentUser(signal?: AbortSignal): Promise<AuthSessionResponse> {
  return requestJSON<AuthSessionResponse>("/api/v1/auth/me", { signal });
}

export function setupAdmin(payload: {
  bootstrap_secret: string;
  username: string;
  display_name: string;
  password: string;
}): Promise<AuthSessionResponse> {
  return requestJSON<AuthSessionResponse>("/api/v1/setup", {
    method: "POST",
    body: payload,
  });
}

export function loginUser(payload: {
  username: string;
  password: string;
}): Promise<AuthSessionResponse> {
  return requestJSON<AuthSessionResponse>("/api/v1/auth/login", {
    method: "POST",
    body: payload,
  });
}

export async function logoutUser(): Promise<void> {
  await requestJSON<{ status: string }>("/api/v1/auth/logout", { method: "POST" });
  resetCSRFToken();
}

export async function fetchConnections(signal?: AbortSignal): Promise<ConnectionProfileView[]> {
  const data = await requestJSON<{ connections: ConnectionProfileView[] }>("/api/v1/connections", {
    signal,
  });
  return data.connections;
}

export interface SaveConnectionPayload {
  name: string;
  dialect: "mysql" | "mariadb";
  host: string;
  port: number;
  default_database: string;
  tls_mode: "verify_full" | "verify_ca" | "preferred";
  ssl_ca_path?: string;
  username: string;
  password?: string;
  clear_password?: boolean;
  read_only: boolean;
  is_production: boolean;
}

export async function createConnection(
  payload: SaveConnectionPayload,
): Promise<ConnectionProfileView> {
  const data = await requestJSON<{ connection: ConnectionProfileView }>("/api/v1/connections", {
    method: "POST",
    body: payload,
  });
  return data.connection;
}

export async function updateConnection(
  id: string,
  payload: Partial<SaveConnectionPayload>,
): Promise<ConnectionProfileView> {
  const data = await requestJSON<{ connection: ConnectionProfileView }>(
    `/api/v1/connections/${encodeURIComponent(id)}`,
    {
      method: "PATCH",
      body: payload,
    },
  );
  return data.connection;
}

export async function deleteConnection(id: string): Promise<void> {
  await requestJSON<{ status: string }>(`/api/v1/connections/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export async function checkConnection(id: string): Promise<ConnectionDiagnostic> {
  const data = await requestJSON<{ diagnostic: ConnectionDiagnostic }>(
    `/api/v1/connections/${encodeURIComponent(id)}/check`,
    { method: "POST" },
  );
  return data.diagnostic;
}

export async function fetchSchemas(
  connectionId: string,
  refresh = false,
  signal?: AbortSignal,
): Promise<{ schemas: SchemaInfo[]; cached: boolean }> {
  const suffix = refresh ? "?refresh=true" : "";
  return requestJSON<{ schemas: SchemaInfo[]; cached: boolean }>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/schemas${suffix}`,
    { signal },
  );
}

export async function fetchTables(
  connectionId: string,
  schemaName: string,
  refresh = false,
  signal?: AbortSignal,
): Promise<{ schema: string; tables: TableSummary[]; cached: boolean }> {
  const params = new URLSearchParams({ schema: schemaName });
  if (refresh) {
    params.set("refresh", "true");
  }
  return requestJSON<{ schema: string; tables: TableSummary[]; cached: boolean }>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/tables?${params.toString()}`,
    { signal },
  );
}

export async function fetchTableMetadata(
  connectionId: string,
  schemaName: string,
  tableName: string,
  refresh = false,
  signal?: AbortSignal,
): Promise<{ metadata: TableMetadata; cached: boolean }> {
  const params = new URLSearchParams({ schema: schemaName, table: tableName });
  if (refresh) {
    params.set("refresh", "true");
  }
  return requestJSON<{ metadata: TableMetadata; cached: boolean }>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/table-metadata?${params.toString()}`,
    { signal },
  );
}

export function browseTablePage(
  connectionId: string,
  payload: BrowsePageRequest,
  signal?: AbortSignal,
): Promise<BrowsePageResponse> {
  return requestJSON<BrowsePageResponse>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/browse`,
    {
      method: "POST",
      body: payload,
      signal,
    },
  );
}

export function fetchBrowseCell(
  connectionId: string,
  payload: BrowseCellRequest,
  signal?: AbortSignal,
): Promise<BrowseCellResponse> {
  return requestJSON<BrowseCellResponse>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/browse/cell`,
    {
      method: "POST",
      body: payload,
      signal,
    },
  );
}

export function countTableRows(
  connectionId: string,
  payload: BrowseCountRequest,
  signal?: AbortSignal,
): Promise<BrowseCountResponse> {
  return requestJSON<BrowseCountResponse>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/browse/count`,
    {
      method: "POST",
      body: payload,
      signal,
    },
  );
}

export type QueryExecutionStatus =
  | "queued"
  | "running"
  | "completed"
  | "truncated"
  | "failed"
  | "cancelled"
  | "unknown";

export type QueryCancelState =
  | "none"
  | "cancel_requested"
  | "local_stopped"
  | "server_confirmed"
  | "unknown_outcome";

export interface AppliedQueryLimits {
  max_rows: number;
  max_bytes: number;
  max_columns: number;
  cell_preview_bytes: number;
  timeout_ms: number;
}

export interface SqlQueryCreateRequest {
  sql: string;
  schema?: string;
  max_rows?: number;
  timeout_ms?: number;
}

export interface SqlQueryCreateResponse {
  query_id: string;
  status: QueryExecutionStatus;
  statement_type: string;
  can_explain: boolean;
  limits: AppliedQueryLimits;
  expires_at: string;
}

export interface SqlQuerySnapshot {
  query_id: string;
  connection_id: string;
  database_name: string;
  statement_type: string;
  status: QueryExecutionStatus;
  cancel_state: QueryCancelState;
  limits: AppliedQueryLimits;
  rows_returned: number;
  bytes_sent: number;
  truncated: boolean;
  truncation_reason?: string;
  error_code?: string;
  error_message?: string;
  server_ownership_verified: boolean;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  duration_ms: number;
}

export interface SqlCancelResponse {
  query_id: string;
  status: QueryExecutionStatus;
  cancel_state: QueryCancelState;
  local_stopped: boolean;
  server_kill_attempted: boolean;
  server_kill_confirmed: boolean;
  message: string;
}

export interface SqlExplainRequest {
  sql: string;
  schema?: string;
}

export interface SqlExplainPlanRow {
  id: string;
  select_type: string;
  table: string;
  partitions?: string;
  type: string;
  possible_keys: string;
  key: string;
  key_len: string;
  ref: string;
  rows: number;
  filtered: string;
  extra: string;
}

export interface SqlExplainResponse {
  dialect: "mysql" | "mariadb";
  version: string;
  rows: SqlExplainPlanRow[];
  warnings: string[];
  estimated_rows_max: number;
  duration_ms: number;
}

export interface SqlColumnMeta {
  ordinal: number;
  name: string;
  database_type: string;
  is_binary: boolean;
  is_numeric: boolean;
  nullable: boolean;
}

export interface SqlStreamMetaEvent {
  type: "meta";
  query_id: string;
  statement_type: string;
  columns: SqlColumnMeta[];
  limits: AppliedQueryLimits;
}

export interface SqlStreamRowsEvent {
  type: "rows";
  rows: CellPayload[][];
  rows_so_far: number;
  bytes_so_far: number;
}

export interface SqlStreamTerminalEvent {
  type: "terminal";
  status: QueryExecutionStatus;
  cancel_state: QueryCancelState;
  rows_returned: number;
  bytes_sent: number;
  truncated: boolean;
  truncation_reason?: string;
  duration_ms: number;
  error_code?: string;
  error_message?: string;
  server_ownership_verified: boolean;
}

export function createSqlQuery(
  connectionId: string,
  payload: SqlQueryCreateRequest,
  signal?: AbortSignal,
): Promise<SqlQueryCreateResponse> {
  return requestJSON<SqlQueryCreateResponse>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/queries`,
    {
      method: "POST",
      body: payload,
      signal,
    },
  );
}

export function getSqlQueryStatus(
  queryId: string,
  signal?: AbortSignal,
): Promise<SqlQuerySnapshot> {
  return requestJSON<SqlQuerySnapshot>(`/api/v1/queries/${encodeURIComponent(queryId)}`, {
    signal,
  });
}

export function cancelSqlQuery(
  queryId: string,
  signal?: AbortSignal,
): Promise<SqlCancelResponse> {
  return requestJSON<SqlCancelResponse>(
    `/api/v1/queries/${encodeURIComponent(queryId)}/cancel`,
    {
      method: "POST",
      signal,
    },
  );
}

export function explainSqlQuery(
  connectionId: string,
  payload: SqlExplainRequest,
  signal?: AbortSignal,
): Promise<SqlExplainResponse> {
  return requestJSON<SqlExplainResponse>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/explain`,
    {
      method: "POST",
      body: payload,
      signal,
    },
  );
}
