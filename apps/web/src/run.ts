import { useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { toast } from "sonner";
import { drafts, passed } from "./api";
import { projectQuery, useBench, useRunSent, useRunTests, useStopRun } from "./data/projects";
import { tr } from "./i18n";

const stopped = () => toast(tr("Run stopped. Nothing was saved."), { id: "stopped" });

/**
 * Runs all the tests of a project and says how it went. `shownAt` is another page that shows
 * the result by itself.
 */
export function useRun(id: string, shownAt?: string) {
  const client = useQueryClient();
  const router = useRouter();
  const running = useBench(id).data?.running;
  const sent = useRunSent(id);
  const run = useRunTests(id, {
    // Only what ran is saved: text typed meanwhile stays a draft.
    onSaved: (text) => {
      if (drafts.get(id) === text) drafts.delete(id);
    },
    onSuccess: async (v) => {
      if (!v) return void stopped();
      const at = router.state.location.pathname;
      if (at === `/projects/${id}` || at === shownAt) return;
      const { project, versions } = await client.fetchQuery(projectQuery(id));
      const ran = Object.values(versions.find(({ n }) => n === v.n)?.results ?? {});
      const good = ran.filter(passed).length;
      (good === ran.length ? toast.success : toast.warning)(tr("{0} of {1} tests pass in v{2}", good, ran.length, v.n), {
        description: project.name,
        action: { label: tr("See results"), onClick: () => void router.navigate({ to: "/projects/$id", params: { id } }) },
      });
    },
  });
  const stop = useStopRun(id, { onSuccess: stopped });
  return { start: (text: string, repeats?: number, model?: string) => run.mutate({ text, repeats, model }), error: run.error, busy: sent || !!running, sent, running, stop };
}

export type Run = ReturnType<typeof useRun>;
