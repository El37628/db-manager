import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiClientError, fetchHealth, fetchReadiness } from "@/lib/api/client";

describe("API client", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("fetches health payload successfully", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      new Response(JSON.stringify({ status: "ok", phase: 1, version: "0.1.0" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );

    const data = await fetchHealth();
    expect(data).toEqual({ status: "ok", phase: 1, version: "0.1.0" });
  });

  it("parses structured ApiClientError with request_id", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          error: {
            code: "service_unavailable",
            message: "internal storage is unavailable",
            request_id: "req-999",
          },
        }),
        {
          status: 503,
          headers: { "Content-Type": "application/json" },
        },
      ),
    );

    await expect(fetchReadiness()).rejects.toMatchObject({
      name: "ApiClientError",
      status: 503,
      code: "service_unavailable",
      message: "internal storage is unavailable",
      requestId: "req-999",
    });
  });

  it("falls back gracefully on non-JSON error responses", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      new Response("Bad Gateway", {
        status: 502,
        headers: { "Content-Type": "text/plain", "X-Request-ID": "req-502" },
      }),
    );

    try {
      await fetchReadiness();
      expect.unreachable("expected fetchReadiness to throw");
    } catch (err) {
      expect(err).toBeInstanceOf(ApiClientError);
      const apiErr = err as ApiClientError;
      expect(apiErr.status).toBe(502);
      expect(apiErr.requestId).toBe("req-502");
    }
  });
});
