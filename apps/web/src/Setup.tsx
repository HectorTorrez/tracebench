import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useBlocker, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { api, ApiError, drafts, type Project, useConfig } from "./api";
import { Failed } from "./Failed";
import { Loading } from "./Loading";
import { plural, tr } from "./i18n";
import { type Draft, draftOf, type Edit, removeCase, removeTool } from "./setup/draft";
import { HowToRun } from "./setup/HowToRun";
import { Carry, DangerZone, Settings } from "./setup/Settings";
import { Tests } from "./setup/Tests";
import { Tools } from "./setup/Tools";
import { confirm, ProjectHead, type Tab } from "./ui";

/** How long to wait after the last change before saving. */
const SAVE_DELAY = 800;
/** How long to wait before trying again when the server doesn't answer. */
const RETRY_DELAY = 5_000;

export function SetupRoute() {
  const { id } = useParams({ from: "/projects/$id/setup" });
  const { tab } = useSearch({ from: "/projects/$id/setup" });
  return <SetupPage key={id} id={id} tab={tab} />;
}

function SetupPage({ id, tab }: { id: string; tab: Tab }) {
  const workspace = !!useConfig()?.workspace;
  const bench = useQuery({ queryKey: ["project", id], queryFn: () => api.project(id), refetchOnMount: "always", refetchInterval: workspace ? 2_500 : false });
  // The form copies the project once, so it must not start from an old cached one. Once it
  // is open, a refetch that fails must not close it.
  const [opened] = useState(Date.now);
  const fresh = bench.dataUpdatedAt >= opened;
  if (!bench.data || !fresh) {
    if (bench.error) return <Failed title={tr("Couldn't open this project")} error={bench.error} retry={() => void bench.refetch()} />;
    return <Loading label={tr("Loading the project…")} />;
  }
  const { project, filePath, promptFile } = bench.data;
  return (
    <>
      <ProjectHead {...project} cases={project.cases.length} tools={project.tools.length} filePath={filePath} promptFile={promptFile} />
      <Editor project={project} hasAgentKey={bench.data.hasAgentKey} filePath={filePath} tab={tab} />
    </>
  );
}

function Editor({ project, hasAgentKey, filePath, tab }: { project: Project; hasAgentKey: boolean; filePath?: string; tab: Tab }) {
  const [draft, setDraft] = useState(() => draftOf(project));
  const [dirty, setDirty] = useState(false);
  const [external, setExternal] = useState(!!project.agentUrl);
  const [incomplete, setIncomplete] = useState(false);
  // The project as saved that this draft starts from.
  const revision = useRef(project.revision ?? 0);
  // Deleting leaves the page on purpose, so it skips the warning about unsaved changes.
  const leaving = useRef(false);
  const form = useRef<HTMLFormElement>(null);
  // A name that isn't valid stays in its field, so it is only known from the typing.
  const typed = useRef(false);
  const tried = useRef<Draft>(null);
  const now = useRef(draft);
  useEffect(() => {
    now.current = draft;
  }, [draft]);
  const client = useQueryClient();
  const navigate = useNavigate();
  const config = useConfig();
  const { tools, cases } = draft;
  const runnable = external || !!project.example || config?.simulated === false;

  const edit: Edit = useCallback((change) => {
    setDraft(change);
    setDirty(true);
  }, []);

  const save = useMutation({
    // The prompt is left out: it belongs to the results, and a run may have changed it.
    mutationFn: (d: Draft) => api.saveProject({ ...d, prompt: undefined, revision: revision.current }),
    meta: { quiet: true }, // the bar below says it, and stays
    scope: { id: `save-${project.id}` }, // one at a time, so an older save never lands last
    onMutate: (d) => {
      tried.current = d;
      typed.current = false;
      setIncomplete(false);
      setDirty(false);
    },
    onError: () => setDirty(true),
    onSuccess: async (saved) => {
      revision.current = saved.revision ?? 0;
      await Promise.all([
        client.invalidateQueries({ queryKey: ["project", project.id] }),
        client.invalidateQueries({ queryKey: ["projects"] }),
      ]);
    },
  });
  const { mutate, isPending: saving } = save;
  const failure = dirty && !saving ? save.error : null;
  const status = failure instanceof ApiError ? failure.status : 0;
  const conflict = status === 409;
  // The server may be back in a moment. Anything else fails again until the draft changes.
  const temporary = failure !== null && (status === 0 || status >= 500);

  const remove = useMutation({
    mutationFn: () => api.deleteProject(project.id),
    onSuccess: async () => {
      leaving.current = true;
      drafts.delete(project.id);
      toast.success(tr("Project deleted"), { description: project.name });
      await navigate({ to: "/" });
      client.removeQueries({ queryKey: ["project", project.id] });
      await client.invalidateQueries();
    },
  });
  const reset = useMutation({
    mutationFn: () => api.reset(project.id),
    onSuccess: async () => {
      leaving.current = true;
      drafts.delete(project.id);
      toast.success(tr("Example reset"));
      await client.invalidateQueries();
      await navigate({ to: "/projects/$id", params: { id: project.id } });
    },
  });

  const open = (p: Project) => {
    revision.current = p.revision ?? 0;
    typed.current = false;
    setDraft(draftOf(p));
    setExternal(!!p.agentUrl);
    setDirty(false);
    save.reset();
  };
  /** After someone else saved: take theirs, or save this draft over it. */
  const resolve = useMutation({
    mutationFn: async (_: "theirs" | "mine") => client.fetchQuery({ queryKey: ["project", project.id], queryFn: () => api.project(project.id), staleTime: 0 }),
    onSuccess: ({ project: latest }, choice) => {
      if (choice === "theirs") return open(latest);
      revision.current = latest.revision ?? 0;
      mutate(now.current);
    },
  });

  // Matching :valid, unlike checkValidity(), doesn't open sections or move the focus while typing.
  const valid = () => form.current?.matches(":valid") ?? true;
  const removing = remove.isPending || remove.isSuccess || reset.isPending || reset.isSuccess;
  useEffect(() => {
    if (!dirty || saving || removing || conflict || (tried.current === draft && !temporary)) return;
    const t = setTimeout(() => {
      if (valid()) mutate(draft);
      else setIncomplete(true);
    }, tried.current === draft ? RETRY_DELAY : SAVE_DELAY);
    return () => clearTimeout(t);
  }, [draft, dirty, saving, removing, conflict, temporary, mutate]);

  // With nothing to lose here, a change made somewhere else just shows up.
  const { reset: resetSave } = save;
  useEffect(() => {
    if (!dirty && !saving && !typed.current && (project.revision ?? 0) > revision.current) {
      revision.current = project.revision ?? 0;
      typed.current = false;
      setDraft(draftOf(project));
      setExternal(!!project.agentUrl);
      setDirty(false);
      resetSave();
    }
  }, [project, dirty, saving, resetSave]);

  const unsaved = () => dirty || saving || (typed.current && !valid());
  useBlocker({
    shouldBlockFn: async ({ current, next }) => {
      if (leaving.current || current.pathname === next.pathname || !unsaved()) return false;
      if (!conflict && valid() && await save.mutateAsync(draft).then(() => true, () => false)) return false;
      return !(await confirm({ title: tr("Leave without saving?"), text: tr("Your last changes couldn't be saved and will be lost."), action: tr("Leave"), danger: true }));
    },
    enableBeforeUnload: () => !leaving.current && unsaved(),
  });

  // Undo changes this form, so it goes away with it.
  const undos = useRef(new Set<string | number>());
  useEffect(() => {
    const shown = undos.current;
    return () => shown.forEach((id) => toast.dismiss(id));
  }, []);
  const removed = useCallback((title: string, name: string, tab: Tab, { draft, undo }: ReturnType<typeof removeCase>) => {
    edit(() => draft);
    form.current?.querySelector<HTMLElement>(`[data-tab="${tab}"] [data-add]`)?.focus({ preventScroll: true });
    undos.current.add(toast(title, { description: name || undefined, duration: 10_000, action: { label: tr("Undo"), onClick: () => edit(undo) } }));
  }, [edit]);
  const dropCase = useCallback((id: string) => {
    const name = now.current.cases.find((c) => c.id === id)?.title ?? "";
    removed(tr("Test removed"), name, "cases", removeCase(now.current, id));
  }, [removed]);
  const dropTool = useCallback(async (key: string) => {
    const name = now.current.tools.find((t) => t.key === key)?.name ?? "";
    const users = now.current.cases.filter((c) => c.checks.some((k) => k.tool === name)).length;
    if (users > 0 && !(await confirm({ title: tr("Remove this tool"), text: tr("Remove {0}? Its checks in {1} go too.", name, plural(users, "test")), action: tr("Remove"), danger: true }))) return;
    removed(tr("Tool removed"), name, "tools", removeTool(now.current, key));
  }, [removed]);

  return (
    <form
      ref={form}
      className="setup"
      onSubmit={(e) => {
        e.preventDefault();
        if (!conflict) mutate(draft);
      }}
      onInput={() => {
        typed.current = true;
      }}
      // The browser can't point at a field in another tab or a closed section, so open it first.
      onInvalidCapture={(e) => {
        const at = (e.target as HTMLElement).closest<HTMLElement>("[data-tab]")?.dataset.tab as Tab | undefined;
        if (at && at !== tab) void navigate({ to: "/projects/$id/setup", params: { id: project.id }, search: { tab: at } });
        for (let d = (e.target as HTMLElement).closest("details"); d; d = d.parentElement?.closest("details") ?? null) d.open = true;
      }}
    >
      {tab !== "settings" && !runnable && config && (
        <div className="mb-4">
          <HowToRun><p><strong>{tr("You can write these tests now, but nothing can run them yet.")}</strong></p></HowToRun>
        </div>
      )}
      <section hidden={tab !== "cases"} data-tab="cases">
        <Tests cases={cases} tools={tools} edit={edit} onRemove={dropCase} />
      </section>
      <section hidden={tab !== "tools"} data-tab="tools">
        <Tools tools={tools} external={external} edit={edit} onRemove={dropTool} />
      </section>
      <section hidden={tab !== "settings"} data-tab="settings">
        <Settings draft={draft} savedUrl={dirty || saving ? undefined : project.agentUrl} external={external} setExternal={setExternal} hasAgentKey={hasAgentKey} edit={edit}>
          <Carry project={project} dirty={dirty || saving} />
          <DangerZone name={project.name} example={!!project.example} filePath={filePath} resetting={reset.isPending} deleting={remove.isPending} onReset={reset.mutate} onDelete={remove.mutate} />
        </Settings>
      </section>

      {conflict ? (
        <div className="save flex-wrap" role="alert">
          <p className="flex-1 basis-80">
            <strong>{tr("This project changed somewhere else, such as another tab.")}</strong>{" "}
            {tr("Loading the latest loses your last edits here. Keeping yours replaces the tests, tools and settings saved there.")}
          </p>
          <Button type="button" disabled={resolve.isPending} onClick={() => resolve.mutate("theirs")}>{tr("Load the latest")}</Button>
          <Button type="button" variant="outline" disabled={resolve.isPending} onClick={() => resolve.mutate("mine")}>{tr("Keep mine")}</Button>
        </div>
      ) : (
        <div className="save" hidden={!dirty && !saving && !save.isSuccess}>
          <Button type="submit" disabled={!dirty || saving}>{saving ? tr("Saving…") : tr("Save")}</Button>
          <span role="status">
            {failure ? <span className="error">{tr("Your changes weren't saved")}: {failure.message}{temporary && <> {tr("Trying again on its own.")}</>}</span>
              : dirty && incomplete ? tr("Not saved yet: fill in the required fields, or press Save to find them.")
              : dirty ? tr("Changes save on their own.")
              : save.isSuccess ? <>{tr("Saved.")} {cases.length > 0 && runnable && <Link to="/projects/$id" params={{ id: project.id }}>{tr("Run the tests")}</Link>}</> : null}
          </span>
        </div>
      )}
    </form>
  );
}
