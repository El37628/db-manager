import * as React from "react";
import { QueryClient, useQuery } from "@tanstack/react-query";
import {
  fetchAuthStatus,
  fetchConnections,
  fetchCurrentUser,
  fetchHealth,
  fetchReadiness,
  fetchSchemas,
  fetchTableMetadata,
  fetchTables,
} from "@/lib/api/client";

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
export const AUTH_STATUS_QUERY_KEY = ["auth", "status"] as const;
export const AUTH_ME_QUERY_KEY = ["auth", "me"] as const;
export const CONNECTIONS_QUERY_KEY = ["connections", "list"] as const;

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

export function useAuthStatusQuery() {
  return useQuery({
    queryKey: AUTH_STATUS_QUERY_KEY,
    queryFn: ({ signal }) => fetchAuthStatus(signal),
    staleTime: 10_000,
  });
}

export function useAuthMeQuery(enabled: boolean) {
  return useQuery({
    queryKey: AUTH_ME_QUERY_KEY,
    queryFn: ({ signal }) => fetchCurrentUser(signal),
    enabled,
    retry: false,
    staleTime: 30_000,
  });
}

export function useConnectionsQuery(enabled = true) {
  return useQuery({
    queryKey: CONNECTIONS_QUERY_KEY,
    queryFn: ({ signal }) => fetchConnections(signal),
    enabled,
    staleTime: 15_000,
  });
}

export function useSchemasQuery(connectionId: string | null) {
  return useQuery({
    queryKey: ["explorer", connectionId, "schemas"] as const,
    queryFn: ({ signal }) => fetchSchemas(connectionId!, false, signal),
    enabled: Boolean(connectionId),
    staleTime: 60_000,
  });
}

export function useTablesQuery(connectionId: string | null, schemaName: string, expanded: boolean) {
  return useQuery({
    queryKey: ["explorer", connectionId, "tables", schemaName] as const,
    queryFn: ({ signal }) => fetchTables(connectionId!, schemaName, false, signal),
    enabled: Boolean(connectionId) && Boolean(schemaName) && expanded,
    staleTime: 60_000,
  });
}

export function useTableMetadataQuery(
  connectionId: string | undefined,
  schemaName: string | undefined,
  tableName: string | undefined,
) {
  return useQuery({
    queryKey: ["explorer", connectionId, "table-meta", schemaName, tableName] as const,
    queryFn: ({ signal }) => fetchTableMetadata(connectionId!, schemaName!, tableName!, false, signal),
    enabled: Boolean(connectionId) && Boolean(schemaName) && Boolean(tableName),
    staleTime: 60_000,
  });
}

export function useDocumentTitle(title: string) {
  React.useEffect(() => {
    document.title = `${title} — DB Manager`;
  }, [title]);
}
