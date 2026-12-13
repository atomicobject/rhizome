import { useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { recordFinderOpen } from "../api/client";
import { queryKeys } from "../api/queryKeys";

export function useRecordFinderOpen() {
  const client = useQueryClient();

  // Home may already be visible again when the open reaches the server.
  return useCallback(
    (path: string) => {
      void recordFinderOpen(path).then(async () => {
        const history = { queryKey: queryKeys.search.opened() };
        // Invalidation alone reuses a pending first read, which can predate this open.
        await client.cancelQueries(history);
        await client.invalidateQueries(history);
      });
    },
    [client],
  );
}
