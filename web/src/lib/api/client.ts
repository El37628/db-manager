export interface HealthResponse {
  status: "ok";
  phase: number;
  version: string;
}

export interface ReadinessResponse {
  status: "ready";
  storage: "ok";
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

async function requestJSON<T>(url: string, signal?: AbortSignal): Promise<T> {
  const response = await fetch(url, {
    method: "GET",
    headers: {
      Accept: "application/json",
    },
    credentials: "same-origin",
    signal,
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

  return (await response.json()) as T;
}

export function fetchHealth(signal?: AbortSignal): Promise<HealthResponse> {
  return requestJSON<HealthResponse>("/api/v1/health", signal);
}

export function fetchReadiness(signal?: AbortSignal): Promise<ReadinessResponse> {
  return requestJSON<ReadinessResponse>("/api/v1/ready", signal);
}
