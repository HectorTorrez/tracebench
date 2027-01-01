import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ago, count, ms, passed, traceEnv, type TraceSummary } from "./api";
import { claudeCode, EXAMPLES, terminal } from "./connect";
import { useConfig } from "./data/account";
import { useProjects } from "./data/projects";
import { useArrivingTraces, useDeleteTraces, useTraces } from "./data/traces";
import { NewCase } from "./NewCase";
import { Failed } from "./Failed";
import { Loading } from "./Loading";
import { confirm, Copy, Empty, Modal, ModalClose, Icon, Page, Picker, Segments, Status } from "./ui";
import { tr, lang } from "./i18n";

export function TracesPage() {
  const { view } = useSearch({ from: "/traces" });
  return <Traces key={view ?? "received"} received={view !== "runs"} />;
}

function Traces({ received }: { received: boolean }) {
  const { q = "", status, project, service, connect } = useSearch({ from: "/traces" });
  const navigate = useNavigate();
  const source = received ? "otlp" : "demo";
  const filtered = q !== "" || !!status || !!project || !!service;
  const traces = useTraces({ source, service, search: q, status, project });
  const projects = useProjects();
  const names = useMemo(() => new Map(projects.data?.map((p) => [p.id, p.name])), [projects.data]);
  const [connecting, setConnecting] = useState(!!connect);
  useEffect(() => {
    if (connect) {
      setConnecting(true);
      void navigate({ to: "/traces", search: (old) => ({ ...old, connect: undefined }), replace: true, resetScroll: false });
    }
  }, [connect]);
  const [testing, setTesting] = useState<string>();
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const list = useMemo(() => traces.data && [...new Map(traces.data.pages.flat().map((t) => [t.id, t])).values()], [traces.data]);
  const services = useMemo(() => [...new Set([...(list ?? []).map((t) => t.service).filter((s): s is string => !!s), ...(service ? [service] : [])])].sort(), [list, service]);
  const chosen = list?.filter((t) => picked.has(t.id)) ?? [];

  const filter = (change: { q?: string; status?: "failed" | "ok"; project?: string; service?: string }) => void navigate({
    to: "/traces",
    search: (old) => ({ ...old, ...change }),
    replace: true,
    resetScroll: false,
  });
  const [search, setSearch] = useState(q);
  const sent = useRef(q);
  useEffect(() => {
    if (q === sent.current) return;
    sent.current = q;
    setSearch(q);
  }, [q]);
  useEffect(() => {
    const to = search.trim();
    if (to === sent.current) return;
    const t = setTimeout(() => {
      sent.current = to;
      filter({ q: to || undefined });
    }, 250);
    return () => clearTimeout(t);
  }, [search]);

  const remove = useDeleteTraces({
    onSuccess: ({ deleted }) => {
      setPicked(new Set());
      toast.success(tr("Traces deleted: {0}", count(deleted)));
    },
  });
  const toggle = (id: string, on: boolean) => setPicked((old) => {
    const next = new Set(old);
    if (on) next.add(id);
    else next.delete(id);
    return next;
  });

  return (
    <Page
      title={tr("Traces")}
      actions={received ? <Button type="button" variant={list?.length || filtered ? "outline" : "default"} onClick={() => setConnecting(true)}>{tr("Send traces from your agent")}</Button> : undefined}
    >
      <nav className="tabs" aria-label={tr("Traces")}>
        <Link to="/traces" search={{}} className={received ? "active" : ""} activeProps={{ className: "" }} aria-current={received ? "page" : undefined}>{tr("From your agents")}</Link>
        <Link to="/traces" search={{ view: "runs" }} className={received ? "" : "active"} activeProps={{ className: "" }} aria-current={received ? undefined : "page"}>{tr("From test runs")}</Link>
      </nav>
      {traces.error && !list && <Failed title={tr("Couldn't open the traces")} error={traces.error} retry={() => void traces.refetch()} />}
      {traces.isPending && <Loading label={tr("Loading traces…")} />}
      {list?.length === 0 && !filtered && !traces.isPlaceholderData && (received
        ? <Empty title={tr("Waiting for the first trace")}>{tr("Point your agent's OpenTelemetry exporter at TraceBench. Its runs appear here by themselves, and you can turn the ones that fail into tests.")}</Empty>
        : <Empty title={tr("No test runs yet")}>{tr("Run a project's tests to see each one here.")}</Empty>)}
      {list && (list.length > 0 || filtered) && (
        <>
          <div className="find">
            <Input type="search" aria-label={tr("Search name, input, or tool")} value={search} placeholder={tr("Search name, input, or tool")} maxLength={200} onChange={(e) => setSearch(e.target.value)} />
            <Segments
              label={tr("Result")}
              value={status ?? "all"}
              onChange={(v) => filter({ status: v === "all" ? undefined : v })}
              options={[
                { value: "all", label: tr("All") },
                { value: "failed", label: received ? tr("With errors") : tr("Failed") },
                { value: "ok", label: received ? tr("No errors") : tr("Passed") },
              ]}
            />
            {received && services.length > 0 && (
              <Picker
                aria-label={tr("Service")}
                value={service ?? "all"}
                onChange={(v) => filter({ service: v === "all" ? undefined : v })}
                options={[{ value: "all", label: tr("Every service") }, ...services.map((s) => ({ value: s, label: s }))]}
              />
            )}
            {!received && (projects.data?.length ?? 0) > 1 && (
              <Picker
                aria-label={tr("Project")}
                value={project ?? "all"}
                onChange={(v) => filter({ project: v === "all" ? undefined : v })}
                options={[{ value: "all", label: tr("Every project") }, ...projects.data!.map((p) => ({ value: p.id, label: p.name }))]}
              />
            )}
            <p className="fine" role="status">{traces.isPlaceholderData ? tr("Searching…") : filtered ? tr("{0} found", `${count(list.length)}${traces.hasNextPage ? "+" : ""}`) : ""}</p>
          </div>
          {list.length === 0 ? (
            <Empty title={tr("No trace matches")} actions={<Button type="button" variant="outline" onClick={() => {
              setSearch("");
              filter({ q: undefined, status: undefined, project: undefined, service: undefined });
            }}>{tr("Clear the filters")}</Button>}>{tr("Try another name, or look at all of them.")}</Empty>
          ) : (
            <Table className="list">
              <TableHeader>
                <TableRow>
                  {received && <TableHead className="pick-cell"><Checkbox aria-label={tr("Select all")} checked={chosen.length === list.length ? true : chosen.length > 0 ? "indeterminate" : false} onCheckedChange={(on) => setPicked(new Set(on === true ? list.map((t) => t.id) : []))} /></TableHead>}
                  <TableHead>{received ? tr("Agent run") : tr("Test")}</TableHead>
                  <TableHead className="extra">{tr("Result")}</TableHead>
                  {!received && <TableHead>{tr("Project")}</TableHead>}
                  <TableHead className="extra text-right">{tr("Time")}</TableHead>
                  <TableHead className="extra">{tr("When")}</TableHead>
                  <TableHead><span className="sr-only">{tr("Actions")}</span></TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {list.filter((t) => !remove.deleting.has(t.id)).map((t) => (
                  <TableRow key={t.id}>
                    {received && <TableCell className="pick-cell"><Checkbox aria-label={tr("Select {0}", t.name || tr("Unnamed run"))} checked={picked.has(t.id)} onCheckedChange={(on) => toggle(t.id, on === true)} /></TableCell>}
                    <TableCell className="min-w-32 whitespace-normal [overflow-wrap:anywhere]">
                      <Link to="/traces/$id" params={{ id: t.id }} className="row-link" title={t.name}><span className="line-clamp-3">{t.name || tr("Unnamed run")}</span></Link>
                      <div className="flex flex-wrap items-center gap-2 mt-0.5">
                        {received && t.service && <code className="text-xs opacity-75">{t.service}</code>}
                        {received && t.testedBy && (
                          <Link to="/projects/$id" params={{ id: t.testedBy.projectId }} className="text-xs underline opacity-85">
                            {tr("Has test")} ({t.testedBy.projectName})
                          </Link>
                        )}
                      </div>
                      <small><Result t={t} /> {ago(t.createdAt)}</small>
                    </TableCell>
                    <TableCell className="extra"><Result t={t} /></TableCell>
                    {!received && <TableCell className="min-w-28 whitespace-normal [overflow-wrap:anywhere]">{t.projectId ? <>{names.get(t.projectId)}{t.forkedFrom && ` (${tr("another prompt tried")})`}</> : t.forkedFrom ? tr("Received trace (another prompt tried)") : ""}</TableCell>}
                    <TableCell className="extra text-right">{ms(t.durationMs)}</TableCell>
                    <TableCell className="extra" title={new Date(t.createdAt).toLocaleString(lang)}>{ago(t.createdAt)}</TableCell>
                    <TableCell><div className="row-end">{received && <Button type="button" variant="outline" size="sm" aria-label={tr("Create test: {0}", t.name || tr("Unnamed run"))} onClick={() => setTesting(t.id)}>{tr("Create test")}</Button>}<Icon name="next" /></div></TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
          {traces.hasNextPage && (
            <Button type="button" variant="outline" className="mt-4" aria-disabled={traces.isFetchingNextPage || undefined} onClick={() => !traces.isFetchingNextPage && void traces.fetchNextPage()}>
              {traces.isFetchingNextPage ? tr("Loading…") : tr("Load older traces")}
            </Button>
          )}
          {chosen.length > 0 && (
            <div className="picked" role="region" aria-label={tr("Selected traces")}>
              <span role="status">{tr("{0} selected", count(chosen.length))}</span>
              <Button type="button" variant="ghost" size="sm" onClick={() => setPicked(new Set())}>{tr("Clear")}</Button>
              <Button type="button" variant="destructive" size="sm" disabled={remove.isPending} onClick={async () => {
                const ids = chosen.map((t) => t.id);
                if (await confirm({ title: tr("Delete traces"), text: tr("Delete the selected traces ({0})? Their shared links stop working. Tests made from them stay. This can't be undone.", count(ids.length)), action: tr("Delete"), danger: true })) remove.mutate(ids);
              }}>{remove.isPending ? tr("Deleting…") : tr("Delete")}</Button>
            </div>
          )}
        </>
      )}
      {connecting && <Connect onClose={() => setConnecting(false)} />}
      {testing && <NewCase traceId={testing} onClose={() => setTesting(undefined)} />}
    </Page>
  );
}

function Result({ t }: { t: TraceSummary }) {
  if (t.checks.length > 0) return <Status ok={passed(t)} />;
  return t.status === "error" ? <Status ok={false}>{tr("Had an error")}</Status> : <span className="muted">{tr("No errors")}</span>;
}

function Connect({ onClose }: { onClose: () => void }) {
  const accounts = useConfig()?.accounts;
  const { data: list } = useArrivingTraces();
  const [before, setBefore] = useState<ReadonlySet<string>>();
  if (list && !before) setBefore(new Set(list.map((t) => t.id)));
  const [sdk, setSdk] = useState("any");
  const example = EXAMPLES.find((e) => e.id === sdk);
  const env = traceEnv(accounts ? `<${tr("your trace key")}>` : undefined);
  const arrived = before && list?.find((t) => !before.has(t.id));
  return (
    <Modal wide title={tr("Send traces from your agent")} onClose={onClose}>
      <div className="form">
        <Segments label={tr("Your agent's SDK")} value={sdk} onChange={setSdk} options={[{ value: "any", label: tr("Any SDK") }, { value: "plan", label: tr("Claude Code (your plan)") }, ...EXAMPLES.map((e) => ({ value: e.id, label: e.label }))]} />
        {sdk === "plan" ? (
          <>
            <p>{tr("With your Claude subscription there is no API key to set: Claude Code uses the session you already have. In a terminal, set these variables:")}</p>
            <Copy key="plan-terminal" text={claudeCode(env)} />
            <p>{tr("In the same terminal, ask it something, or start the agent of yours that runs claude:")}</p>
            <Copy key="plan-run" text={`claude -p "${tr("Does it rain much in Lima?")}"`} />
            <p className="fine">{tr("If it says there is no session, run claude auth login. These variables send what you write and what its tools read to this TraceBench, only from that terminal.")}</p>
          </>
        ) : example ? (
          <>
            <p className="fine">{tr("This example uses an API key, which is charged apart from your Claude or ChatGPT subscription. If you only have a Claude subscription, choose Claude Code.")}</p>
            <p>{tr("In a terminal, install the packages and set the variables, with your own keys:")}</p>
            <Copy key={`${sdk}-terminal`} text={terminal(example, env)} />
            <p>{tr("Save this as {0} and run {1} in the same terminal. It makes one call to the model, which costs a little.", example.file, example.run)}</p>
            <Copy key={`${sdk}-code`} text={example.code} />
            <p className="fine">{sdk === "vercel"
              ? tr("In your own agent, copy the lines up to registerTelemetry and run them once, when it starts. This is for version 7 of the AI SDK.")
              : tr("In your own agent, copy the setup and put each run inside a start_as_current_span, so that all its calls arrive as one trace.")}</p>
          </>
        ) : (
          <>
            <p>{tr("Set these variables where your agent runs:")}</p>
            <Copy text={env} />
          </>
        )}
        {accounts && <p>{tr("The trace key only lets your agent send traces here: it isn't the key of a model. Create it in")} <Link to="/account">{tr("Account")}</Link>.</p>}
        {sdk === "any" && <p className="fine">
          {tr("Protobuf and JSON both work; gRPC doesn't. Turn on content capture in your SDK so the messages come too.")}
        </p>}
        {!accounts && sdk === "any" && (
          <>
            <p>{tr("No agent at hand? Send a sample trace from the TraceBench folder:")}</p>
            <Copy text={`./scripts/send-sample-trace.sh ${location.origin}`} />
          </>
        )}
        <footer>
          <p role="status">{arrived ? <><strong>{tr("Trace received.")}</strong> <Link to="/traces/$id" params={{ id: arrived.id }}>{tr("Open it")}</Link></> : before && before.size > 0 ? tr("Waiting for a new trace…") : tr("Waiting for the first trace…")}</p>
          <ModalClose variant={arrived ? "default" : "outline"}>{tr("Done")}</ModalClose>
        </footer>
      </div>
    </Modal>
  );
}
