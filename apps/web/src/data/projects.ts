import { keepPreviousData, queryOptions, useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type Bench, type Project } from "../api";
import { fromServer } from "../i18n";
import { FILES_POLL, useConfig } from "./account";
import { type After, recover } from "./client";
import { keys } from "./keys";
import { forget, sync } from "./sync";

/** A project with its versions and results. */
export const projectQuery = (id: string) => queryOptions({ queryKey: keys.projects.detail(id), queryFn: () => api.project(id) });

/** With `tracebench dev` the files can change at any moment. */
const usePoll = () => {
  const files = !!useConfig()?.workspace;
  return (q: Parameters<typeof recover>[0]) => (files ? FILES_POLL : recover(q));
};

export function useProjects() {
  return useQuery({ queryKey: keys.projects.list, queryFn: api.projects, refetchInterval: usePoll() });
}

/** `fresh` asks for it again on opening, even if it was just loaded. */
export function useProject(id: string | undefined, { fresh = false } = {}) {
  return useQuery({ ...projectQuery(id ?? ""), enabled: !!id, refetchOnMount: fresh ? "always" : true, refetchInterval: usePoll() });
}

/** Whether a run was sent from any page of this tab and has not ended. */
export const useRunSent = (id: string) => useIsMutating({ mutationKey: keys.projects.run(id) }) > 0;

/** A project with its results. While its tests run, it keeps asking how they are going. */
export function useBench(id: string) {
  const sent = useRunSent(id);
  const client = useQueryClient();
  const bench = useProject(id);
  // Asking for every result once a second would be a lot of them. This is only how many are done.
  useQuery({
    queryKey: keys.projects.progress(id),
    queryFn: async () => {
      const { running } = await api.running(id);
      const key = keys.projects.detail(id);
      const had = client.getQueryData<Bench>(key)?.running;
      if (running) {
        // It keeps its age: the rest of the project is as old as it was.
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

/**
 * Runs all the tests of a project. The answer is null when someone stopped the run. The run
 * goes on if the person leaves, so its state comes from `useBench` and `useRunSent`.
 */
export function useRunTests(id: string, { onSaved, onSuccess }: {
  /** Before the results refresh. */
  onSaved: (text: string) => void; onSuccess: After<{ n: number } | null>;
}) {
  const client = useQueryClient();
  return useMutation({
    mutationKey: keys.projects.run(id),
    mutationFn: ({ text, repeats, model }: { text: string; repeats?: number; model?: string }) => api.addVersion(id, text, repeats, model).catch((e: Error) => {
      if (e.message === fromServer("the run was stopped")) return null;
      throw e;
    }),
    // Another tab may be running them.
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

/** What the model understood in a prompt. Only the examples have rules. */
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

/** Opens a project made from the example, which is created if there is none yet. */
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

/**
 * Saves a project, one save at a time so an older one never lands last. `body` is read when its
 * turn comes, because the save before it changes the revision.
 */
export function useSaveProject<Vars>(id: string, { body, onMutate, onError, onSuccess, quiet }: {
  body: (vars: Vars) => Parameters<typeof api.saveProject>[0];
  onMutate?: (vars: Vars) => void;
  onError?: () => void;
  /** Before the project refreshes. */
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

/** `onSuccess` has to leave the page of the project. */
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

/** Saved apart from the project, because the server never sends it back. */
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

/** It saves nothing, so there is nothing to refresh. */
export const useTryAgent = (id: string) => useMutation({ mutationFn: (message: string) => api.tryAgent(id, message), meta: { quiet: true } });

/** Asks a model for tests. It saves nothing: the ones chosen go in the draft of the project. */
export const useSuggestTests = (id: string) =>
  useMutation({ mutationFn: async (signal: AbortSignal) => (await api.suggest(id, signal)).suggestions, meta: { quiet: true } });

/** Loads the project again for sure, such as to see what someone else saved. */
export function useLatestProject<Vars>(id: string, { onSuccess }: { onSuccess: After<Bench, Vars> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (_: Vars) => client.fetchQuery({ ...projectQuery(id), staleTime: 0 }),
    onSuccess: (bench, vars) => void onSuccess(bench, vars),
  });
}
