import { keepPreviousData, queryOptions, useInfiniteQuery, useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type Project, type Trace, type TraceFilter } from "../api";
import type { After } from "./client";
import { keys } from "./keys";
import { forget, sync } from "./sync";

const PAGE = 200;

export const traceQuery = (id: string) => queryOptions({ queryKey: keys.traces.detail(id), queryFn: () => api.trace(id) });
export const useTrace = (id: string) => useQuery(traceQuery(id));

export function useTraces(filter: Pick<TraceFilter, "source" | "service" | "search" | "status" | "project">) {
  return useInfiniteQuery({
    queryKey: keys.traces.page(filter),
    queryFn: ({ pageParam, signal }) => api.traces({ ...filter, before: pageParam }, signal),
    initialPageParam: undefined as number | undefined,
    getNextPageParam: (page, pages) => {
      const before = new Set(pages.slice(0, -1).flat().map((t) => t.id));
      return page.length >= PAGE && page.some((t) => !before.has(t.id)) ? page.at(-1)!.createdAt + 1 : undefined;
    },
    placeholderData: keepPreviousData,
    refetchInterval: ({ state }) => ((state.data?.pages.length ?? 1) > 1 ? 15_000 : 3_000),
  });
}

export const useFoundTraces = (search: string) => useQuery({
  queryKey: keys.traces.found(search),
  queryFn: ({ signal }) => api.traces({ search, limit: 6 }, signal),
  enabled: search.length > 1,
  placeholderData: keepPreviousData,
});

export const useArrivingTraces = () =>
  useQuery({ queryKey: keys.traces.arriving, queryFn: () => api.traces({ source: "otlp", limit: 20 }), refetchInterval: 2_000, gcTime: 0 });

export const useCaseDraft = (traceId: string) => useQuery({ queryKey: keys.traces.draft(traceId), queryFn: () => api.draftCase(traceId) });

export function useDeleteTraces({ onSuccess }: { onSuccess: After<{ deleted: number }> }) {
  const client = useQueryClient();
  const mutation = useMutation({
    mutationFn: api.deleteTraces,
    onSuccess: async (res, ids) => {
      forget.traces(client, ids);
      await onSuccess(res);
      await sync.tracesDeleted(client, ids);
    },
  });
  return { ...mutation, deleting: new Set(mutation.isPending ? mutation.variables : []) as ReadonlySet<string> };
}

export function useAddCase(traceId: string, { onSuccess }: { onSuccess: After<Project> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: Parameters<typeof api.addCase>[1]) => api.addCase(traceId, body),
    onSuccess: async (project) => {
      await sync.projectSaved(client, project.id);
      await onSuccess(project);
    },
  });
}

export function useForkTrace(id: string, { onSuccess }: { onSuccess: After<Trace, { spanId: string; prompt: string }> }) {
  const client = useQueryClient();
  const mutationKey = keys.traces.fork(id);
  const mutation = useMutation({
    mutationKey,
    mutationFn: ({ spanId, prompt }: { spanId: string; prompt: string }) => api.fork(id, spanId, prompt),
    onSuccess: async (trace, from) => {
      client.setQueryData(traceQuery(trace.id).queryKey, trace);
      void client.invalidateQueries({ queryKey: keys.traces.lists });
      await onSuccess(trace, from);
    },
  });
  return { ...mutation, busy: useIsMutating({ mutationKey }) > 0 };
}
