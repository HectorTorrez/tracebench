import { useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { toast } from "sonner";
import { api, type Bench, drafts, passed, useConfig } from "./api";
import { fromServer, tr } from "./i18n";

const runKey = (id: string) => ["run", id];
const stopped = () => toast(tr("Run stopped. Nothing was saved."), { id: "stopped" });

/** A project with its results. While its tests run, it keeps asking how they are going. */
export function useBench(id: string) {
  const sent = useIsMutating({ mutationKey: runKey(id) }) > 0;
  const workspace = !!useConfig()?.workspace;
  const client = useQueryClient();
  const bench = useQuery({
    queryKey: ["project", id],
    queryFn: () => api.project(id),
    enabled: id !== "",
    refetchInterval: (q) => (workspace ? 2_500 : q.state.status === "error" && q.state.data ? 5_000 : false),
  });
  // Asking for every result once a second would be a lot of them. This is only how many are done.
  useQuery({
    queryKey: ["running", id],
    queryFn: async () => {
      const { running } = await api.running(id);
      const key = ["project", id];
      const had = client.getQueryData<Bench>(key)?.running;
      if (running) {
        // It keeps its age: the rest of the project is as old as it was.
        client.setQueryData<Bench>(key, (old) => old && { ...old, running }, { updatedAt: client.getQueryState(key)?.dataUpdatedAt });
      } else if (had) await client.invalidateQueries({ queryKey: key });
      return running;
    },
    enabled: id !== "" && (sent || !!bench.data?.running),
    refetchInterval: 700,
    gcTime: 0,
  });
  return bench;
}

/**
 * Runs all the tests of a project. The run goes on if the person leaves, so its state comes
 * from the server and from every page's mutations, not only from this component.
 * `shownAt` is another page that shows the result by itself.
 */
export function useRun(id: string, shownAt?: string) {
  const client = useQueryClient();
  const router = useRouter();
  const running = useBench(id).data?.running;
  const sent = useIsMutating({ mutationKey: runKey(id) }) > 0;

  const run = useMutation({
    mutationKey: runKey(id),
    mutationFn: ({ text, repeats, model }: { text: string; repeats?: number; model?: string }) => api.addVersion(id, text, repeats, model).catch((e: Error) => {
      if (e.message === fromServer("the run was stopped")) return null;
      throw e;
    }),
    // Another tab may be running them.
    onError: () => client.invalidateQueries({ queryKey: ["project", id] }),
    onSuccess: async (v, { text }) => {
      // Only what ran is saved: text typed meanwhile stays a draft.
      if (v && drafts.get(id) === text) drafts.delete(id);
      await client.invalidateQueries();
      if (!v) return void stopped();
      const at = router.state.location.pathname;
      if (at === `/projects/${id}` || at === shownAt) return;
      const { project, versions } = await client.fetchQuery({ queryKey: ["project", id], queryFn: () => api.project(id), staleTime: 5_000 });
      const ran = Object.values(versions.find(({ n }) => n === v.n)?.results ?? {});
      const good = ran.filter(passed).length;
      (good === ran.length ? toast.success : toast.warning)(tr("{0} of {1} tests pass in v{2}", good, ran.length, v.n), {
        description: project.name,
        action: { label: tr("See results"), onClick: () => void router.navigate({ to: "/projects/$id", params: { id } }) },
      });
    },
  });
  const stop = useMutation({
    mutationFn: () => api.stopRun(id),
    onSuccess: async () => {
      stopped();
      await client.invalidateQueries({ queryKey: ["project", id] });
    },
  });
  return { start: (text: string, repeats?: number, model?: string) => run.mutate({ text, repeats, model }), error: run.error, busy: sent || !!running, sent, running, stop };
}

export type Run = ReturnType<typeof useRun>;
