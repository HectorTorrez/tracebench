import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useRouter, useSearch } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RadioGroup } from "@/components/ui/radio-group";
import { ago, api, passed, type ProjectFile, type ProjectSummary, useConfig, useWorkspaceQuery } from "./api";
import { Failed } from "./Failed";
import { canRun, Choice, Empty, Field, Icon, Modal, ModalClose, Page, Score } from "./ui";
import { HowToRun } from "./setup/HowToRun";
import { Loading } from "./Loading";
import { matches } from "./text";
import { Spark } from "./Trend";
import { tr, plural } from "./i18n";

/** From how many projects a search is worth its place. */
const MANY = 8;
const GUIDE = "tracebench-guide-hidden";

/** Opens a failed test of an example, which is where a prompt can be tried. */
function useExample(projects: ProjectSummary[] | undefined) {
  const client = useQueryClient();
  const router = useRouter();
  const config = useConfig();
  return useMutation({
    mutationFn: async () => {
      const id = projects?.find((p) => p.example)?.id ?? (await api.addProject({ name: "", example: config?.examples[0]?.id })).id;
      return client.fetchQuery({ queryKey: ["project", id], queryFn: () => api.project(id) });
    },
    onSuccess: async ({ project, versions }) => {
      void client.invalidateQueries({ queryKey: ["projects"] });
      if (router.state.location.pathname !== "/") return;
      const failed = Object.values(versions.at(-1)?.results ?? {}).find((t) => !passed(t));
      if (failed) await router.navigate({ to: "/traces/$id", params: { id: failed.id } });
      else await router.navigate({ to: "/projects/$id", params: { id: project.id } });
    },
  });
}

export function ProjectsPage() {
  const config = useConfig();
  const isWorkspace = !!config?.workspace;
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects, refetchInterval: isWorkspace ? 2_500 : false });
  const ws = useWorkspaceQuery(isWorkspace);
  // In the address, so the palette can open it from any page.
  const adding = useSearch({ from: "/" }).create === true;
  const router = useRouter();
  const setAdding = (on: boolean) => {
    // Creating a project leaves this page, and the dialog closing after that must not come back to it.
    if (router.state.location.pathname === "/") void router.navigate({ to: "/", search: on ? { create: true } : {}, replace: true, resetScroll: false });
  };
  const [search, setSearch] = useState("");
  const found = projects.data?.filter((p) => matches(`${p.name} ${p.filePath ?? ""}`, search.trim()));
  const [guide, setGuide] = useState(() => localStorage.getItem(GUIDE) === null);
  const example = useExample(projects.data);
  const tryIt = (
    <Button type="button" disabled={!projects.data} aria-disabled={example.isPending || undefined} onClick={() => !example.isPending && example.mutate()}>
      {example.isPending ? tr("Opening…") : tr("Try it with an example")}
    </Button>
  );
  const empty = projects.data?.length === 0;
  const wsErrors = ws.data?.errors ?? config?.workspace?.errors ?? [];
  return (
    <Page
      title={tr("Projects")}
      about={isWorkspace
        ? tr("Synced with *.tracebench.json files in {0}. Edits here write directly to disk.", config.workspace!.name)
        : tr("A project is one agent and the tests it has to pass.")}
      actions={<Button type="button" variant={!isWorkspace && guide ? "outline" : "default"} onClick={() => setAdding(true)}><Icon name="plus" /> {tr("New project")}</Button>}
    >
      {wsErrors.length > 0 && (
        <div className="callout workspace-errors" role="alert">
          <p><strong>{tr("Some project files couldn't be read")}</strong></p>
          <ul>
            {wsErrors.map((e) => <li key={e.file}><code>{e.file}</code>: {e.error}</li>)}
          </ul>
        </div>
      )}
      {!isWorkspace && guide && (
        <section className="guide" aria-label={tr("How TraceBench works")}>
          <h2>{tr("Find the step where your agent went wrong")}</h2>
          <p>{tr("Replay a run, change the prompt at that step and see which tests it fixes or breaks.")}</p>
          <ol>
            <li>{tr("Open a failed test.")}</li>
            <li>{tr("Try another prompt from the step that went wrong.")}</li>
            <li>{tr("Run all the tests to see what it fixes or breaks.")}</li>
          </ol>
          <div className="actions">
            {tryIt}
            <Button type="button" variant="outline" onClick={() => setAdding(true)}>{tr("Connect your agent")}</Button>
            <Button type="button" variant="ghost" onClick={() => {
              localStorage.setItem(GUIDE, "1");
              setGuide(false);
            }}>{tr("Hide this guide")}</Button>
          </div>
        </section>
      )}
      {projects.error && !projects.data && <Failed title={tr("Couldn't open your projects")} error={projects.error} retry={() => void projects.refetch()} />}
      {projects.isPending && <Loading label={tr("Loading projects…")} />}
      {projects.data && projects.data.length > 0 && (
        <>
          {projects.data.length >= MANY && (
            <div className="find">
              <Input type="search" aria-label={tr("Search projects")} placeholder={tr("Search projects")} value={search} onChange={(e) => setSearch(e.target.value)} />
            </div>
          )}
          {found!.length === 0 ? <p className="notice" role="status">{tr("Nothing matches that search.")}</p> : (
            <ul className="projects">
              {found!.map((p) => <li key={p.id}><Row p={p} /></li>)}
            </ul>
          )}
        </>
      )}
      {empty && (
        <Empty title={isWorkspace ? tr("No *.tracebench.json files yet") : tr("You have no projects yet")} actions={
          <>
            <Button type="button" variant={!isWorkspace && guide ? "outline" : "default"} onClick={() => setAdding(true)}>{tr("New project")}</Button>
            {(!guide || isWorkspace) && tryIt}
          </>
        }>{isWorkspace
          ? tr("Create a project here or run \"tracebench init\" in your terminal to scaffold one in git.")
          : tr("Create one for your agent, or start from a finished example.")}</Empty>
      )}
      {adding && <NewProject onClose={() => setAdding(false)} />}
    </Page>
  );
}

function Row({ p }: { p: ProjectSummary }) {
  const config = useConfig();
  const state = config && !canRun(p, config) ? tr("Nothing can run its tests yet")
    : p.cases === 0 ? tr("No tests yet")
    : p.versions === 0 ? tr("Not run yet")
    : p.current < p.cases ? tr("{0} to run again", plural(p.cases - p.current, "test"))
    : p.passing === p.cases ? tr("All passing")
    : tr("{0} failing", p.cases - p.passing);
  return (
    <Link to="/projects/$id" params={{ id: p.id }}>
      <span className="who">
        <strong>{p.name}</strong>
        <span>
          {p.filePath && <code className="file-tag">{p.filePath}</code>}
          {p.filePath && " · "}
          {p.example ? tr("Example") : p.agentUrl ? tr("Your agent") : tr("Runs on a model")}
          {p.lastRun ? tr(", last run {0}", ago(p.lastRun)) : ""}
        </span>
      </span>
      <span className="how">
        {p.cases > 0 && <Score passing={p.passing} current={p.current} cases={p.cases} />}
        <span>{state}</span>
      </span>
      <span aria-hidden="true"><Spark points={p.trend} /></span>
      <span className="tally">{p.versions > 0 && p.current > 0 ? <><b>{p.passing}</b> {tr("of")} {p.cases}</> : null}</span>
      <Icon name="next" />
    </Link>
  );
}

function NewProject({ onClose }: { onClose: () => void }) {
  const config = useConfig();
  const client = useQueryClient();
  const router = useRouter();
  const open = useRef(true);
  useEffect(() => {
    open.current = true;
    return () => {
      open.current = false;
    };
  }, []);
  const [name, setName] = useState("");
  const [from, setFrom] = useState("agent");
  const [agentUrl, setAgentUrl] = useState("");
  const [file, setFile] = useState<ProjectFile>();
  const [fileError, setFileError] = useState("");
  const read = async (picked?: File) => {
    setFile(undefined);
    setFileError("");
    if (!picked) return;
    try {
      const read = JSON.parse(await picked.text()) as ProjectFile;
      if (!Array.isArray(read?.cases)) throw new Error();
      setFile(read);
      setName(read.name ?? "");
    } catch {
      setFileError(tr("That isn't a project file. Export one from a project's settings, or use a .tracebench.json file."));
    }
  };
  const importing = from === "file";
  const example = config?.examples.find((x) => x.id === from);
  const create = useMutation({
    mutationFn: () => api.addProject({ name, example: example?.id, agentUrl: from === "agent" ? agentUrl : undefined, project: importing ? file : undefined }),
    onSuccess: async (p) => {
      await client.invalidateQueries({ queryKey: ["projects"] });
      const go = () => p.example
        ? router.navigate({ to: "/projects/$id", params: { id: p.id } })
        : router.navigate({ to: "/projects/$id/setup", params: { id: p.id }, search: { tab: "cases" } });
      // Someone who closed this or left is doing something else.
      const waiting = open.current;
      toast.success(tr("Project created"), { description: p.name, action: waiting ? undefined : { label: tr("Open it"), onClick: () => void go() } });
      if (waiting) await go();
    },
  });
  return (
    <Modal title={tr("New project")} onClose={onClose}>
      <form className="form" onSubmit={(e) => {
        e.preventDefault();
        create.mutate();
      }}>
        <fieldset>
          <legend>{tr("What do you want to test?")}</legend>
          <RadioGroup value={from} onValueChange={setFrom}>
          <Choice value="agent" title={tr("An agent I already have")}>
            {tr("TraceBench sends each test to its URL.")}
          </Choice>
          <Choice value="model" title={tr("A prompt and tools I define here")}>
            {!config?.simulated ? tr("Runs on {0}.", config?.model)
              : tr("You can write it now. To run it, you need a real model.")}
          </Choice>
          {config?.examples.map((x) => (
            <Choice key={x.id} value={x.id} title={tr("A copy of {0}", x.name)}>
              {tr("A finished example to experiment with.")}
            </Choice>
          ))}
          <Choice value="file" title={tr("A project from a file")}>
            {tr("Exported from TraceBench, or the .tracebench.json of a repository.")}
          </Choice>
          </RadioGroup>
        </fieldset>
        {from === "model" && <HowToRun />}
        {importing && (
          <>
            <Field label={tr("Project file")} required error={fileError || undefined}>
              <Input type="file" required accept=".json,application/json" onChange={(e) => void read(e.target.files?.[0])} />
            </Field>
            {file && <p className="fine" role="status">{plural(file.cases.length, "test")}, {plural(file.tools?.length ?? 0, "tool")}{file.agentUrl && <>. {tr("Its tests are sent to {0}.", file.agentUrl)}</>}</p>}
            {!!(file as { promptFile?: string } | undefined)?.promptFile && !file?.prompt && <p className="callout">{tr("The prompt of this project is in another file, {0}. Paste it in the editor after importing.", (file as { promptFile?: string }).promptFile)}</p>}
          </>
        )}
        <Field label={tr("Project name")} required={!example}>
          <Input required={!example} maxLength={100} value={name} placeholder={example?.name} onChange={(e) => setName(e.target.value)} />
        </Field>
        {from === "agent" && (
          <Field label={tr("Agent URL")} required hint={tr("You can see the format it has to answer with in the project's settings.")}>
            <Input type="url" required pattern="https?://.+" placeholder="https://" value={agentUrl} onChange={(e) => setAgentUrl(e.target.value)} />
          </Field>
        )}
        <footer>
          <ModalClose variant="outline">{tr("Cancel")}</ModalClose>
          <Button type="submit" disabled={create.isPending || (importing && !file)}>{create.isPending ? tr("Creating…") : tr("Create project")}</Button>
        </footer>
      </form>
    </Modal>
  );
}
