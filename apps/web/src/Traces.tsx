import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ago, api, count, ms, passed, traceEnv, type TraceSummary, useConfig } from "./api";
import { NewCase } from "./NewCase";
import { Failed } from "./Failed";
import { Loading } from "./Loading";
import { confirm, Copy, Empty, Modal, ModalClose, Page, Picker, Segments, Status } from "./ui";
import { tr, lang } from "./i18n";

/** What the server sends at a time. */
const PAGE = 200;

export function TracesPage() {
  const { view } = useSearch({ from: "/traces" });
  return <Traces key={view ?? "received"} received={view !== "runs"} />;
}

function Traces({ received }: { received: boolean }) {
  const { q = "", status, project } = useSearch({ from: "/traces" });
  const navigate = useNavigate();
  const client = useQueryClient();
  const source = received ? "otlp" : "demo";
  const filtered = q !== "" || !!status || !!project;
  const traces = useInfiniteQuery({
    queryKey: ["traces", source, q, status, project],
    queryFn: ({ pageParam }) => api.traces({ source, search: q, status, project, before: pageParam }),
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
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects });
  const names = new Map(projects.data?.map((p) => [p.id, p.name]));
  const [connecting, setConnecting] = useState(false);
  const [testing, setTesting] = useState<string>();
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const list = traces.data && [...new Map(traces.data.pages.flat().map((t) => [t.id, t])).values()];
  const chosen = list?.filter((t) => picked.has(t.id)) ?? [];

  const filter = (change: { q?: string; status?: "failed" | "ok"; project?: string }) => void navigate({
    to: "/traces",
    search: (old) => ({ ...old, ...change }),
    replace: true,
    resetScroll: false,
  });
  // The field answers at once and the search follows, so it isn't one request for each letter.
  const [search, setSearch] = useState(q);
  const sent = useRef(q);
  useEffect(() => {
    if (q === sent.current) return;
    sent.current = q; // it came from the address, such as with the Back button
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

  const remove = useMutation({
    mutationFn: api.deleteTraces,
    onSuccess: async ({ deleted }, ids) => {
      setPicked(new Set());
      ids.forEach((id) => client.removeQueries({ queryKey: ["trace", id] }));
      await client.invalidateQueries();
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
      about={tr("Everything an agent did in one run, step by step.")}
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
            <Input type="search" aria-label={tr("Search by name")} value={search} placeholder={tr("Search by name")} maxLength={200} onChange={(e) => setSearch(e.target.value)} />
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
              filter({ q: undefined, status: undefined, project: undefined });
            }}>{tr("Clear the filters")}</Button>}>{tr("Try another name, or look at all of them.")}</Empty>
          ) : (
            <Table className="list">
              <TableHeader>
                <TableRow>
                  {received && <TableHead className="pick-cell"><Checkbox aria-label={tr("Select all")} checked={chosen.length === list.length ? true : chosen.length > 0 ? "indeterminate" : false} onCheckedChange={(on) => setPicked(new Set(on === true ? list.map((t) => t.id) : []))} /></TableHead>}
                  <TableHead>{received ? tr("Agent run") : tr("Test")}</TableHead>
                  <TableHead className="extra">{tr("Result")}</TableHead>
                  {!received && <TableHead>{tr("Project")}</TableHead>}
                  <TableHead className="extra text-right">{tr("Steps")}</TableHead>
                  <TableHead className="extra text-right">{tr("Time")}</TableHead>
                  <TableHead className="extra text-right">{tr("Tokens")}</TableHead>
                  <TableHead className="extra">{tr("When")}</TableHead>
                  {received && <TableHead><span className="sr-only">{tr("Actions")}</span></TableHead>}
                </TableRow>
              </TableHeader>
              <TableBody>
                {list.map((t) => (
                  <TableRow key={t.id}>
                    {received && <TableCell className="pick-cell"><Checkbox aria-label={tr("Select {0}", t.name || tr("Unnamed run"))} checked={picked.has(t.id)} onCheckedChange={(on) => toggle(t.id, on === true)} /></TableCell>}
                    <TableCell className="min-w-32 whitespace-normal [overflow-wrap:anywhere]"><Link to="/traces/$id" params={{ id: t.id }} className="line-clamp-3" title={t.name}>{t.name || tr("Unnamed run")}</Link><small><Result t={t} /> {ago(t.createdAt)}</small></TableCell>
                    <TableCell className="extra"><Result t={t} /></TableCell>
                    {!received && <TableCell className="min-w-28 whitespace-normal [overflow-wrap:anywhere]">{t.projectId ? <>{names.get(t.projectId)}{t.forkedFrom && ` (${tr("another prompt tried")})`}</> : t.forkedFrom ? tr("Received trace (another prompt tried)") : ""}</TableCell>}
                    <TableCell className="extra text-right">{count(t.spanCount)}</TableCell>
                    <TableCell className="extra text-right">{ms(t.durationMs)}</TableCell>
                    <TableCell className="extra text-right">{t.tokensIn + t.tokensOut > 0 ? count(t.tokensIn + t.tokensOut) : "–"}</TableCell>
                    <TableCell className="extra" title={new Date(t.createdAt).toLocaleString(lang)}>{ago(t.createdAt)}</TableCell>
                    {received && <TableCell className="text-right"><Button type="button" variant="outline" size="sm" aria-label={tr("Create test: {0}", t.name || tr("Unnamed run"))} onClick={() => setTesting(t.id)}>{tr("Create test")}</Button></TableCell>}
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
  // Not the list of the page, which may be filtered.
  const { data: list } = useQuery({ queryKey: ["traces", "arriving"], queryFn: () => api.traces({ source: "otlp", limit: 20 }), refetchInterval: 2_000, gcTime: 0 });
  const [before, setBefore] = useState<ReadonlySet<string>>();
  if (list && !before) setBefore(new Set(list.map((t) => t.id)));
  const arrived = before && list?.find((t) => !before.has(t.id));
  return (
    <Modal title={tr("Send traces from your agent")} onClose={onClose}>
      <div className="form">
        <p>{tr("Set these variables where your agent runs. They work with any OpenTelemetry SDK that exports over HTTP.")}</p>
        <Copy text={traceEnv(accounts ? `<${tr("your trace key")}>` : undefined)} />
        {accounts && <p>{tr("Create your trace key in")} <Link to="/account">{tr("Account")}</Link>.</p>}
        <p className="fine">
          {tr("Protobuf and JSON both work; gRPC doesn't. If TraceBench is the only place your agent reports to, you can set {0} instead.", `OTEL_EXPORTER_OTLP_ENDPOINT=${location.origin}`)}
        </p>
        <p className="fine">{tr("Steps with")} <code>gen_ai.*</code> {tr("attributes are recognised as model and tool steps. Turn on content capture in your SDK so the messages come too.")}</p>
        {!accounts && (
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
