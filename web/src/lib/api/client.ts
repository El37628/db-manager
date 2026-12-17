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

export interface DatabaseLoginServer {
  id: string;
  name: string;
}

export interface AuthStatusResponse {
  bootstrapped: boolean;
  database_servers?: DatabaseLoginServer[];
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
  write_username?: string;
  has_write_password?: boolean;
  read_only: boolean;
  can_write?: boolean;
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
  readonly conflictColumns?: string[];

  constructor(
    status: number,
    code: string,
    message: string,
    requestId = "",
    conflictColumns?: string[],
  ) {
    super(message);
    this.name = "ApiClientError";
    this.status = status;
    this.code = code;
    this.requestId = requestId;
    this.conflictColumns = conflictColumns;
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

  const body = options?.body;
  const isForm = typeof FormData !== "undefined" && body instanceof FormData;
  if (method !== "GET" && method !== "HEAD") {
    if (!isForm) headers["Content-Type"] = "application/json";
    headers["X-CSRF-Token"] = await ensureCSRFToken(options?.signal);
  }

  const response = await fetch(url, {
    method,
    headers,
    body: isForm ? body : body === undefined ? undefined : JSON.stringify(body),
    credentials: "same-origin",
    signal: options?.signal,
  });

  const contentType = response.headers.get("content-type") ?? "";
  const isJSON = contentType.includes("application/json");

  if (!response.ok) {
    if (isJSON) {
      const payload = (await response.json()) as {
        error?: Partial<ApiErrorDetail>;
        conflict_columns?: string[];
      };
      const errDetail = payload.error;
      throw new ApiClientError(
        response.status,
        errDetail?.code ?? "http_error",
        errDetail?.message ?? `Request failed with status ${response.status}`,
        errDetail?.request_id ?? response.headers.get("X-Request-ID") ?? "",
        Array.isArray(payload.conflict_columns) ? payload.conflict_columns : undefined,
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
  server_id?: string;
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
  write_username?: string;
  write_password?: string;
  clear_write_password?: boolean;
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

export async function checkConnection(
  id: string,
  mode: "read" | "write" = "read",
): Promise<ConnectionDiagnostic> {
  const suffix = mode === "write" ? "?mode=write" : "";
  const data = await requestJSON<{ diagnostic: ConnectionDiagnostic }>(
    `/api/v1/connections/${encodeURIComponent(id)}/check${suffix}`,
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

// --- Phase 5: Admin users, connection grants, audit trail, row writes, DDL & pinned transactions ---

export interface ConnectionGrantView {
  id: string;
  user_id: string;
  connection_id: string;
  access_level: "viewer" | "operator";
  allow_write: boolean;
  created_at: string;
}

export interface AuditEventView {
  id: string;
  request_id: string;
  actor_user_id: string;
  connection_id: string;
  database_name: string;
  operation_category: string;
  status: string;
  duration_ms: number;
  created_at: string;
}

export async function listUsers(signal?: AbortSignal): Promise<UserView[]> {
  const data = await requestJSON<{ users: UserView[] }>("/api/v1/users", { signal });
  return data.users;
}

export async function createUserAccount(payload: {
  username: string;
  display_name: string;
  role: "admin" | "operator" | "viewer";
  password: string;
}): Promise<UserView> {
  const data = await requestJSON<{ user: UserView }>("/api/v1/users", {
    method: "POST",
    body: payload,
  });
  return data.user;
}

export async function updateUserAccount(
  id: string,
  payload: {
    display_name: string;
    role: "admin" | "operator" | "viewer";
    is_active: boolean;
  },
): Promise<UserView> {
  const data = await requestJSON<{ user: UserView }>(
    `/api/v1/users/${encodeURIComponent(id)}`,
    {
      method: "PATCH",
      body: payload,
    },
  );
  return data.user;
}

export async function listConnectionGrants(
  connectionId: string,
  signal?: AbortSignal,
): Promise<ConnectionGrantView[]> {
  const data = await requestJSON<{ grants: ConnectionGrantView[] }>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/grants`,
    { signal },
  );
  return data.grants;
}

export async function upsertConnectionGrant(
  connectionId: string,
  payload: { user_id: string; access_level: "viewer" | "operator"; allow_write: boolean },
): Promise<ConnectionGrantView> {
  const data = await requestJSON<{ grant: ConnectionGrantView }>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/grants`,
    {
      method: "POST",
      body: payload,
    },
  );
  return data.grant;
}

export async function deleteConnectionGrant(
  connectionId: string,
  userId: string,
): Promise<void> {
  await requestJSON<{ status: string }>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/grants/${encodeURIComponent(userId)}`,
    { method: "DELETE" },
  );
}

export async function listAuditEvents(
  limit = 50,
  signal?: AbortSignal,
): Promise<AuditEventView[]> {
  const data = await requestJSON<{ events: AuditEventView[] }>(
    `/api/v1/audit?limit=${encodeURIComponent(String(limit))}`,
    { signal },
  );
  return data.events;
}

export interface CellInputPayload {
  mode: "value" | "null" | "default";
  value: string;
  encoding?: "text" | "base64";
}

export interface RowMutationPreviewResponse {
  operation: "insert" | "update" | "delete";
  target: string;
  sql_preview: string;
  warnings: string[];
  requires_confirmation: boolean;
  required_confirmation_text: string;
  confirmation_token?: string;
}

export interface RowMutationResult {
  operation: "insert" | "update" | "delete";
  target: string;
  affected_rows: number;
  last_insert_id?: number;
  sql_preview: string;
  duration_ms: number;
}

export function previewRowMutation(
  connectionId: string,
  payload: {
    schema: string;
    table: string;
    operation: "insert" | "update" | "delete";
    values?: Record<string, CellInputPayload>;
    identity?: Record<string, CellInputPayload>;
    original_values?: Record<string, CellInputPayload>;
  },
): Promise<RowMutationPreviewResponse> {
  return requestJSON<RowMutationPreviewResponse>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/mutations/preview`,
    { method: "POST", body: payload },
  );
}

export function insertTableRow(
  connectionId: string,
  payload: { schema: string; table: string; values: Record<string, CellInputPayload> },
): Promise<RowMutationResult> {
  return requestJSON<RowMutationResult>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/rows/insert`,
    { method: "POST", body: payload },
  );
}

export function updateTableRow(
  connectionId: string,
  payload: {
    schema: string;
    table: string;
    identity: Record<string, CellInputPayload>;
    original_values: Record<string, CellInputPayload>;
    values: Record<string, CellInputPayload>;
  },
): Promise<RowMutationResult> {
  return requestJSON<RowMutationResult>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/rows/update`,
    { method: "POST", body: payload },
  );
}

export function deleteTableRow(
  connectionId: string,
  payload: {
    schema: string;
    table: string;
    identity: Record<string, CellInputPayload>;
    original_values: Record<string, CellInputPayload>;
    confirmation_token: string;
    confirmation_text: string;
  },
): Promise<RowMutationResult> {
  return requestJSON<RowMutationResult>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/rows/delete`,
    { method: "POST", body: payload },
  );
}

export type SchemaOpType =
  | "create_table"
  | "drop_table"
  | "add_column"
  | "modify_column"
  | "drop_column"
  | "create_index"
  | "drop_index";

export interface ColumnSpecPayload {
  name: string;
  data_type: string;
  length?: number;
  precision?: number;
  scale?: number;
  unsigned?: boolean;
  nullable: boolean;
  default_mode?: "none" | "null" | "literal" | "current_timestamp";
  default_value?: string;
  auto_increment?: boolean;
  primary_key?: boolean;
  comment?: string;
}

export interface SchemaOpRequestPayload {
  schema: string;
  table: string;
  operation: SchemaOpType;
  engine?: string;
  columns?: ColumnSpecPayload[];
  column?: ColumnSpecPayload;
  column_name?: string;
  index_name?: string;
  index_columns?: string[];
  unique?: boolean;
}

export interface SchemaPreviewResponse {
  operation: SchemaOpType;
  target: string;
  sql_preview: string;
  structure_diff: {
    before_summary: string;
    after_summary: string;
    changes: string[];
  };
  warnings: string[];
  implicit_commit: boolean;
  required_confirmation_text: string;
  confirmation_token: string;
}

export interface SchemaApplyResponse {
  operation: SchemaOpType;
  target: string;
  sql_preview: string;
  implicit_commit: boolean;
  cache_invalidated: boolean;
  duration_ms: number;
}

export function previewSchemaOp(
  connectionId: string,
  payload: SchemaOpRequestPayload,
): Promise<SchemaPreviewResponse> {
  return requestJSON<SchemaPreviewResponse>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/schema/preview`,
    { method: "POST", body: payload },
  );
}

export function applySchemaOp(
  connectionId: string,
  payload: SchemaOpRequestPayload & {
    confirmation_token: string;
    confirmation_text: string;
  },
): Promise<SchemaApplyResponse> {
  return requestJSON<SchemaApplyResponse>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/schema/apply`,
    { method: "POST", body: payload },
  );
}

export interface WriteSQLPreviewResponse {
  statement_type: string;
  is_ddl: boolean;
  missing_where_warning: boolean;
  target: string;
  sql_preview: string;
  warnings: string[];
  requires_confirmation: boolean;
  confirmation_token: string;
}

export interface WriteSQLExecuteResponse {
  status: "completed" | "failed" | "unknown";
  statement_type: string;
  is_ddl: boolean;
  affected_rows: number;
  last_insert_id?: number;
  duration_ms: number;
  tx_id?: string;
  tx_state: "none" | "open" | "committed" | "rolled_back" | "expired" | "unknown";
  implicit_commit_possible: boolean;
  error_code?: string;
  error_message?: string;
}

export interface TxSessionSnapshot {
  tx_id: string;
  connection_id: string;
  schema: string;
  status: "open" | "committed" | "rolled_back" | "expired" | "unknown";
  statement_count: number;
  ddl_implicit_commit_warning: string;
  created_at: string;
  last_used_at: string;
  idle_expires_at: string;
  max_expires_at: string;
}

export function previewWriteSql(
  connectionId: string,
  payload: { sql: string; schema?: string; tx_id?: string },
): Promise<WriteSQLPreviewResponse> {
  return requestJSON<WriteSQLPreviewResponse>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/sql/write/preview`,
    { method: "POST", body: payload },
  );
}

export function executeWriteSql(
  connectionId: string,
  payload: { sql: string; schema?: string; tx_id?: string; confirmation_token: string },
): Promise<WriteSQLExecuteResponse> {
  return requestJSON<WriteSQLExecuteResponse>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/sql/write/execute`,
    { method: "POST", body: payload },
  );
}

export function beginSqlTransaction(
  connectionId: string,
  payload: { schema?: string } = {},
): Promise<TxSessionSnapshot> {
  return requestJSON<TxSessionSnapshot>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/transactions`,
    { method: "POST", body: payload },
  );
}

export function getSqlTransaction(
  connectionId: string,
  txId: string,
): Promise<TxSessionSnapshot> {
  return requestJSON<TxSessionSnapshot>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/transactions/${encodeURIComponent(txId)}`,
  );
}

export function commitSqlTransaction(
  connectionId: string,
  txId: string,
): Promise<TxSessionSnapshot> {
  return requestJSON<TxSessionSnapshot>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/transactions/${encodeURIComponent(txId)}/commit`,
    { method: "POST" },
  );
}

export function rollbackSqlTransaction(
  connectionId: string,
  txId: string,
): Promise<TxSessionSnapshot> {
  return requestJSON<TxSessionSnapshot>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/transactions/${encodeURIComponent(txId)}/rollback`,
    { method: "POST" },
  );
}

export interface JobTarget {
  connection_id: string;
  schema: string;
  table: string;
}

export type JobStatus = "queued" | "running" | "completed" | "failed" | "cancelled" | "interrupted";

export interface JobView extends JobTarget {
  id: string;
  kind: "export_csv" | "export_jsonl" | "export_sql" | "import_csv";
  status: JobStatus;
  scope: string;
  consistency: string;
  csv_mode?: "raw" | "spreadsheet" | "plain";
  processed_rows: number;
  processed_bytes: number;
  committed_rows: number;
  rejected_rows: number;
  cancel_requested: boolean;
  download_available: boolean;
  error_code?: string;
  error_message?: string;
  created_at: string;
  expires_at?: string;
}

export interface JobList {
  jobs: JobView[];
  upload_limit: number;
}

export interface ExportOptions extends JobTarget {
  format: "csv" | "jsonl" | "sql";
  csv_mode?: "raw" | "spreadsheet";
  scope?: "schema" | "schema_and_data";
}

export interface ImportOptions extends JobTarget {
  encoding: "plain" | "raw";
  mode?: "transactional" | "partial";
  mapping?: Record<string, string>;
}

export interface ImportPreview {
  headers: string[];
  columns: string[];
  sample: string[][];
  mapping: Record<string, string>;
  upload_limit: number;
}

export function listJobs(signal?: AbortSignal) {
  return requestJSON<JobList>("/api/v1/jobs", { signal });
}

export function startExport(body: ExportOptions, signal?: AbortSignal) {
  return requestJSON<JobView>("/api/v1/exports", { method: "POST", body, signal });
}

function importForm(options: ImportOptions, file: File) {
  const form = new FormData();
  form.append("options", JSON.stringify(options));
  form.append("file", file);
  return form;
}

export function previewCsvImport(options: ImportOptions, file: File, signal?: AbortSignal) {
  return requestJSON<ImportPreview>("/api/v1/imports/preview", {
    method: "POST", body: importForm(options, file), signal,
  });
}

export function startCsvImport(options: ImportOptions, file: File, signal?: AbortSignal) {
  return requestJSON<JobView>("/api/v1/imports", {
    method: "POST", body: importForm(options, file), signal,
  });
}

export function jobPath(id: string, suffix: "" | "/events" | "/download" | "/cancel" = "") {
  return `/api/v1/jobs/${encodeURIComponent(id)}${suffix}`;
}

export function requestJobCancellation(id: string) {
  return requestJSON<JobView>(jobPath(id, "/cancel"), { method: "POST" });
}
