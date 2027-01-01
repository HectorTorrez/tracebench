import { Link, useRouter, useSearch } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RadioGroup } from "@/components/ui/radio-group";
import { ago, passed, type ProjectFile, type ProjectSummary } from "./api";
import { useConfig, useProjectFiles } from "./data/account";
import { useAddProject, useOpenExample, useProjects } from "./data/projects";
import { Failed } from "./Failed";
import { canRun, Choice, Empty, Field, Icon, Modal, ModalClose, Page, Score } from "./ui";
import { HowToRun } from "./setup/HowToRun";
import { Loading } from "./Loading";
import { matches } from "./text";
import { tr, plural } from "./i18n";

const MANY = 8;
const GUIDE = "tracebench-guide-hidden";
const isLoopback = (raw: string) => /^https?:\/\/(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(\/|$)/i.test(raw);

function useExample() {
  const router = useRouter();
  return useOpenExample({
    onSuccess: async ({ project, versions }) => {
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
  const projects = useProjects();
  const ws = useProjectFiles(isWorkspace);
  const adding = useSearch({ from: "/" }).create === true;
  const router = useRouter();
  const setAdding = (on: boolean) => {
    if (router.state.location.pathname === "/") void router.navigate({ to: "/", search: on ? { create: true } : {}, replace: true, resetScroll: false });
  };
  const [search, setSearch] = useState("");
  const found = projects.data?.filter((p) => matches(`${p.name} ${p.filePath ?? ""}`, search.trim()));
  const [guide, setGuide] = useState(() => localStorage.getItem(GUIDE) === null);
  const example = useExample();
  const tryIt = (
    <Button type="button" disabled={!projects.data} aria-disabled={example.isPending || undefined} onClick={() => !example.isPending && example.mutate({ id: projects.data?.find((p) => p.example)?.id, example: config?.examples[0]?.id })}>
      {example.isPending ? tr("Opening…") : tr("Try it with an example")}
    </Button>
  );
  const empty = projects.data?.length === 0;
  const guiding = !isWorkspace && guide;
  const wsErrors = ws.data?.errors ?? config?.workspace?.errors ?? [];
  return (
    <Page
      title={tr("Projects")}
      about={isWorkspace ? tr("Changes here are saved to the project files in {0}.", config.workspace!.name) : undefined}
      actions={<Button type="button" variant={guiding || empty ? "outline" : "default"} onClick={() => setAdding(true)}><Icon name="plus" /> {tr("New project")}</Button>}
    >
      {wsErrors.length > 0 && (
        <div className="callout workspace-errors" role="alert">
          <p><strong>{tr("Some project files couldn't be read")}</strong></p>
          <ul>
            {wsErrors.map((e) => <li key={e.file}><code>{e.file}</code>: {e.error}</li>)}
          </ul>
        </div>
      )}
      {guiding && (
        <section className="guide" aria-label={tr("How TraceBench works")}>
          <h2>{tr("Find the step where your agent went wrong")}</h2>
          <p>{tr("Replay a run, change the prompt at that step and see which tests it fixes or breaks.")}</p>
          <div className="actions">
            {tryIt}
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
      {empty && !guiding && (
        <Empty title={isWorkspace ? tr("No *.tracebench.json files yet") : tr("You have no projects yet")} actions={
          <>
            {tryIt}
            <Button type="button" variant="outline" onClick={() => setAdding(true)}>{tr("New project")}</Button>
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
    : tr("{0} of {1} pass", p.passing, p.cases);
  return (
    <Link to="/projects/$id" params={{ id: p.id }}>
      <span>
        <strong>{p.name}</strong>
        {p.filePath ? <code>{p.filePath}</code> : p.lastRun && <span>{tr("Last run {0}", ago(p.lastRun))}</span>}
      </span>
      <span className="how">
        {p.current > 0 && <Score passing={p.passing} current={p.current} cases={p.cases} />}
        <span>{state}</span>
      </span>
      <Icon name="next" />
    </Link>
  );
}

function NewProject({ onClose }: { onClose: () => void }) {
  const config = useConfig();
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
  const [submitted, setSubmitted] = useState(false);
  const importing = from === "file";
  const otlp = from === "otlp";
  const example = config?.examples.find((x) => x.id === from);
  const accounts = !!config?.accounts;
  const trimmedUrl = agentUrl.trim();
  const localUrl = isLoopback(trimmedUrl);
  const nameError = submitted && !example && !otlp && !name.trim() ? tr("Enter a project name.") : undefined;
  const agentUrlError = from !== "agent"
    ? undefined
    : accounts && /^http:\/\//i.test(trimmedUrl) && !localUrl
      ? tr("This server requires a public https:// address or a localhost address (via your connected computer).")
      : submitted && !trimmedUrl
        ? tr("Enter the URL where your agent listens.")
        : submitted && !(accounts ? /^https:\/\/.+/i.test(trimmedUrl) || localUrl : /^https?:\/\/.+/i.test(trimmedUrl))
          ? accounts ? tr("Enter a valid https:// or localhost address.") : tr("Enter a valid http:// or https:// address.")
          : undefined;
  const create = useAddProject({
    onSuccess: async (p) => {
      const go = () => p.example
        ? router.navigate({ to: "/projects/$id", params: { id: p.id } })
        : router.navigate({ to: "/projects/$id/setup", params: { id: p.id }, search: { tab: "cases" } });
      const waiting = open.current;
      toast.success(tr("Project created"), { description: p.name, action: waiting ? undefined : { label: tr("Open it"), onClick: () => void go() } });
      if (waiting) await go();
    },
  });
  return (
    <Modal title={tr("New project")} onClose={onClose}>
      <form className="form" noValidate onSubmit={(e) => {
        e.preventDefault();
        if (otlp) {
          onClose();
          void router.navigate({ to: "/traces", search: { connect: true } });
          return;
        }
        setSubmitted(true);
        const badName = !example && !name.trim();
        const badUrl = from === "agent" && !(accounts ? /^https:\/\/.+/i.test(trimmedUrl) || localUrl : /^https?:\/\/.+/i.test(trimmedUrl));
        if (badName || badUrl || (importing && !file)) return;
        create.mutate({ name, example: example?.id, agentUrl: from === "agent" ? trimmedUrl : undefined, project: importing ? file : undefined });
      }}>
        <fieldset>
          <legend>{tr("What do you want to test?")}</legend>
          <RadioGroup value={from} onValueChange={(v) => { setFrom(v); setSubmitted(false); }}>
            <Choice value="otlp" title={tr("Traces from my agent (OTLP)")}>
              {tr("No custom endpoint needed. Send OpenTelemetry traces and turn failures into tests.")}
            </Choice>
            <Choice value="agent" title={tr("An agent I already have")} />
            <Choice value="model" title={tr("A prompt and tools I define here")} />
            {config?.examples.map((x) => <Choice key={x.id} value={x.id} title={tr("A copy of the example {0}", x.name)} />)}
            <Choice value="file" title={tr("A project from a .tracebench.json file")} />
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
        {!otlp && (
          <Field label={tr("Project name")} required={!example} error={nameError}>
            <Input required={!example} maxLength={100} value={name} placeholder={example?.name} onChange={(e) => setName(e.target.value)} />
          </Field>
        )}
        {from === "agent" && (
          <Field label={tr("Agent URL")} required error={agentUrlError} hint={tr("TraceBench sends each test to this URL. The project's settings show the format of the answer.")}>
            <Input type="url" required pattern="https?://.+" placeholder={accounts ? "https://… or http://localhost:4710" : "http://localhost:4710"} value={agentUrl} onChange={(e) => setAgentUrl(e.target.value)} />
          </Field>
        )}
        <footer>
          <ModalClose variant="outline">{tr("Cancel")}</ModalClose>
          <Button type="submit" disabled={create.isPending || (importing && !file)}>
            {otlp ? tr("Open traces setup") : create.isPending ? tr("Creating…") : tr("Create project")}
          </Button>
        </footer>
      </form>
    </Modal>
  );
}
