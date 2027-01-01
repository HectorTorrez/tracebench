import { keepPreviousData, queryOptions, useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type Bench, type Project } from "../api";
import { fromServer } from "../i18n";
import { FILES_POLL, useConfig } from "./account";
import { type After, recover } from "./client";
import { keys } from "./keys";
import { forget, sync } from "./sync";

export const projectQuery = (id: string) => queryOptions({ queryKey: keys.projects.detail(id), queryFn: () => api.project(id) });

const usePoll = () => {
  const files = !!useConfig()?.workspace;
  return (q: Parameters<typeof recover>[0]) => (files ? FILES_POLL : recover(q));
};

export function useProjects() {
  return useQuery({ queryKey: keys.projects.list, queryFn: api.projects, refetchInterval: usePoll() });
}

export function useProject(id: string | undefined, { fresh = false } = {}) {
  return useQuery({ ...projectQuery(id ?? ""), enabled: !!id, refetchOnMount: fresh ? "always" : true, refetchInterval: usePoll() });
}

export const useRunSent = (id: string) => useIsMutating({ mutationKey: keys.projects.run(id) }) > 0;

export function useBench(id: string) {
  const sent = useRunSent(id);
  const client = useQueryClient();
  const bench = useProject(id);
  useQuery({
    queryKey: keys.projects.progress(id),
    queryFn: async () => {
      const { running } = await api.running(id);
      const key = keys.projects.detail(id);
      const had = client.getQueryData<Bench>(key)?.running;
      if (running) {
        client.setQueryData<Bench>(key, (old) => old && { ...old, running }, { updatedAt: client.getQueryState(key)?.dataUpdatedAt });
      } else if (had) await sync.testsRan(client, id);
      return running;
    },
    enabled: id !== "" && (sent || !!bench.data?.running),
    refetchInterval: 700,
    gcTime: 0,
  });
  return bench;
}

export function useRunTests(id: string, { onSaved, onSuccess }: {
  onSaved: (text: string) => void; onSuccess: After<{ n: number } | null>;
}) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: keys.projects.run(id),
    mutationFn: ({ text, repeats, model, caseIds }: { text: string; repeats?: number; model?: string; caseIds?: string[] }) => api.addVersion(id, text, repeats, model, caseIds).catch((e: Error) => {
      if (e.message === fromServer("the run was stopped")) return null;
      throw e;
    }),
    onError: () => client.invalidateQueries({ queryKey: keys.projects.detail(id) }),
    onSuccess: async (version, { text }) => {
      if (version) onSaved(text);
      await sync.testsRan(client, id);
      await onSuccess(version);
    },
  });
}

export function useStopRun(id: string, { onSuccess }: { onSuccess: After<unknown> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => api.stopRun(id),
    onSuccess: async () => {
      onSuccess(undefined);
      await client.invalidateQueries({ queryKey: keys.projects.detail(id) });
    },
  });
}

export function useRules(example: string | undefined, text: string) {
  return useQuery({
    queryKey: keys.rules(example ?? "", text),
    queryFn: ({ signal }) => api.rules(example ?? "", text, signal),
    placeholderData: keepPreviousData,
    enabled: !!example,
  });
}

export function useAddProject({ onSuccess }: { onSuccess: After<Project> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: api.addProject,
    onSuccess: async (project) => {
      await sync.projectAdded(client);
      await onSuccess(project);
    },
  });
}

export function useOpenExample({ onSuccess }: { onSuccess: After<Bench> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, example }: { id?: string; example?: string }) =>
      client.fetchQuery(projectQuery(id ?? (await api.addProject({ name: "", example })).id)),
    onSuccess: async (bench, { id }) => {
      if (!id) void sync.projectAdded(client);
      await onSuccess(bench);
    },
  });
}

export function useSaveProject<Vars>(id: string, { body, onMutate, onError, onSuccess, quiet }: {
  body: (vars: Vars) => Parameters<typeof api.saveProject>[0];
  onMutate?: (vars: Vars) => void;
  onError?: () => void;
  onSuccess: After<Project, Vars>;
  quiet?: boolean;
}) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (vars: Vars) => api.saveProject(body(vars)),
    meta: { quiet },
    scope: { id: `save-${id}` },
    onMutate: (vars) => onMutate?.(vars),
    onError: () => onError?.(),
    onSuccess: async (saved, vars) => {
      onSuccess(saved, vars);
      await sync.projectSaved(client, id);
    },
  });
}

export function useDeleteProject(id: string, { onSuccess }: { onSuccess: After<unknown> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => api.deleteProject(id),
    onSuccess: async () => {
      forget.project(client, id);
      await onSuccess(undefined);
      await sync.projectDeleted(client, id);
    },
  });
}

export function useResetProject(id: string, { onSuccess }: { onSuccess: After<unknown> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => api.reset(id),
    onSuccess: async () => {
      await sync.projectReset(client, id);
      await onSuccess(undefined);
    },
  });
}

export function useSaveAgentKey(id: string, { onSuccess }: { onSuccess: After<unknown, string> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (key: string) => api.setAgentKey(id, key),
    onSuccess: async (_, key) => {
      onSuccess(undefined, key);
      await client.invalidateQueries({ queryKey: keys.projects.detail(id) });
    },
  });
}

export const useTryAgent = (id: string) => useMutation({ mutationFn: (message: string) => api.tryAgent(id, message), meta: { quiet: true } });

export const useSuggestTests = (id: string) =>
  useMutation({ mutationFn: async (signal: AbortSignal) => (await api.suggest(id, signal)).suggestions, meta: { quiet: true } });

export function useUpdateVersion(id: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ vid, label, pinned }: { vid: number; label?: string; pinned?: boolean }) => api.updateVersion(id, vid, { label, pinned }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: keys.projects.detail(id) });
    },
  });
}

export function useLatestProject<Vars>(id: string, { onSuccess }: { onSuccess: After<Bench, Vars> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (_: Vars) => client.fetchQuery({ ...projectQuery(id), staleTime: 0 }),
    onSuccess: (bench, vars) => void onSuccess(bench, vars),
  });
}
