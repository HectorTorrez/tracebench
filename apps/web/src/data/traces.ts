import { keepPreviousData, queryOptions, useInfiniteQuery, useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type Project, type Trace, type TraceFilter } from "../api";
import type { After } from "./client";
import { keys } from "./keys";
import { forget, sync } from "./sync";

/** What the server sends at a time. */
const PAGE = 200;

export const traceQuery = (id: string) => queryOptions({ queryKey: keys.traces.detail(id), queryFn: () => api.trace(id) });
export const useTrace = (id: string) => useQuery(traceQuery(id));

/** Traces arrive by themselves, so the list keeps asking for them. */
export function useTraces(filter: Pick<TraceFilter, "source" | "search" | "status" | "project">) {
  return useInfiniteQuery({
    queryKey: keys.traces.page(filter),
    queryFn: ({ pageParam, signal }) => api.traces({ ...filter, before: pageParam }, signal),
    initialPageParam: undefined as number | undefined,
    // Several can share a millisecond, so the next page starts on the last one and repeats are dropped.
    getNextPageParam: (page, pages) => {
      const before = new Set(pages.slice(0, -1).flat().map((t) => t.id));
      return page.length >= PAGE && page.some((t) => !before.has(t.id)) ? page.at(-1)!.createdAt + 1 : undefined;
    },
    placeholderData: keepPreviousData,
    // Each refresh asks for every page that is open.
    refetchInterval: ({ state }) => ((state.data?.pages.length ?? 1) > 1 ? 15_000 : 3_000),
  });
}

/** The first traces that match a search of at least two letters. */
export const useFoundTraces = (search: string) => useQuery({
  queryKey: keys.traces.found(search),
  queryFn: ({ signal }) => api.traces({ search, limit: 6 }, signal),
  enabled: search.length > 1,
  placeholderData: keepPreviousData,
});

/** The latest received traces, to tell when a new one comes. */
export const useArrivingTraces = () =>
  useQuery({ queryKey: keys.traces.arriving, queryFn: () => api.traces({ source: "otlp", limit: 20 }), refetchInterval: 2_000, gcTime: 0 });

/** A received trace, read as a test that could be made from it. */
export const useCaseDraft = (traceId: string) => useQuery({ queryKey: keys.traces.draft(traceId), queryFn: () => api.draftCase(traceId) });

/**
 * Optimistic: `deleting` are the traces on their way out, for the page to hide. They come back
 * by themselves if it fails. The cache isn't changed until the server answers, because the
 * list refreshes every few seconds and would bring them back in the meantime.
 */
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

/** Adds a received trace as a test of a project, or of a new one. */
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

/** Continues a run with another prompt. The answer is the whole new trace, so its page opens at once. */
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
  // Also the one sent before leaving this page and coming back.
  return { ...mutation, busy: useIsMutating({ mutationKey }) > 0 };
}
