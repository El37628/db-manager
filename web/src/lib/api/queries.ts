import * as React from "react";
import { QueryClient, useQuery } from "@tanstack/react-query";
import { fetchHealth, fetchReadiness } from "@/lib/api/client";

export function createAppQueryClient(options?: { retry?: boolean | number }) {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: options?.retry ?? 1,
        refetchOnWindowFocus: false,
      },
    },
  });
}

export const HEALTH_QUERY_KEY = ["system", "health"] as const;
export const READINESS_QUERY_KEY = ["system", "readiness"] as const;

export function useHealthQuery() {
  return useQuery({
    queryKey: HEALTH_QUERY_KEY,
    queryFn: ({ signal }) => fetchHealth(signal),
    staleTime: 30_000,
  });
}

export function useReadinessQuery() {
  return useQuery({
    queryKey: READINESS_QUERY_KEY,
    queryFn: ({ signal }) => fetchReadiness(signal),
    staleTime: 15_000,
  });
}

export function useDocumentTitle(title: string) {
  React.useEffect(() => {
    document.title = `${title} — DB Manager`;
  }, [title]);
}
