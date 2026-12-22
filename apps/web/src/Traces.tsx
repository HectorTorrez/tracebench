import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useId, useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ago, api, count, ms, passed, traceEnv, type TraceSummary, useConfig } from "./api";
import { NewCase } from "./NewCase";
import { Failed } from "./Failed";
import { Copy, Empty, Modal, ModalClose, Page, Status } from "./ui";
import { tr, lang } from "./i18n";

/** What the server sends at a time. */
const PAGE = 200;

/** To search without minding capitals or accents. */
const plain = (text: string) => text.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();

export function TracesPage({ view }: { view: "received" | "runs" }) {
  const received = view === "received";
  const source = received ? "otlp" : "demo";
  const traces = useInfiniteQuery({
    queryKey: ["traces", source],
    queryFn: ({ pageParam }) => api.traces(source, pageParam),
    initialPageParam: undefined as number | undefined,
    // Several can share a millisecond, so the next page starts on the last one and repeats are dropped.
    getNextPageParam: (page, pages) => {
      const before = new Set(pages.slice(0, -1).flat().map((t) => t.id));
      return page.length >= PAGE && page.some((t) => !before.has(t.id)) ? page.at(-1)!.createdAt + 1 : undefined;
    },
    refetchInterval: 3_000,
  });
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects });
  const names = new Map(projects.data?.map((p) => [p.id, p.name]));
  const [connecting, setConnecting] = useState(false);
  const [testing, setTesting] = useState<string>();
  const [search, setSearch] = useState("");
  const searchId = useId();
  const list = traces.data && [...new Map(traces.data.pages.flat().filter((t) => t.source === source).map((t) => [t.id, t])).values()];
  const found = list?.filter((t) => plain(t.name || tr("Unnamed run")).includes(plain(search.trim())));

  return (
    <Page
      title={tr("Traces")}
      about={tr("Everything an agent did in one run, step by step.")}
      actions={received ? <Button type="button" variant={list?.length ? "outline" : "default"} onClick={() => setConnecting(true)}>{tr("Send traces from your agent")}</Button> : undefined}
    >
      <nav className="tabs" aria-label={tr("Traces")}>
        <Link to="/traces" search={{}} activeOptions={{ exact: true, includeSearch: true }}>{tr("From your agents")}</Link>
        <Link to="/traces" search={{ view: "runs" }} activeOptions={{ includeSearch: true }}>{tr("From test runs")}</Link>
      </nav>
      {traces.error && !list && <Failed title={tr("Couldn't open the traces")} error={traces.error} retry={() => void traces.refetch()} />}
      {traces.isPending && <p className="notice">{tr("Loading traces…")}</p>}
      {list?.length === 0 && (received
        ? <Empty title={tr("Waiting for the first trace")}>{tr("Point your agent's OpenTelemetry exporter at TraceBench. Its runs appear here by themselves, and you can turn the ones that fail into tests.")}</Empty>
        : <Empty title={tr("No test runs yet")}>{tr("Run a project's tests to see each one here.")}</Empty>)}
      {!!list?.length && (
        <>
          <div className="find">
            <Label htmlFor={searchId} className="sr-only">{tr("Search by name")}</Label>
            <Input id={searchId} type="search" value={search} placeholder={tr("Search by name")} onChange={(e) => setSearch(e.target.value)} />
            <p className="fine" role="status">{search.trim() ? tr("{0} of {1} loaded", count(found!.length), count(list.length)) : ""}</p>
          </div>
          {found!.length === 0 ? <p className="notice">{tr("None of the loaded traces has that name.")}</p> : (
            <Table className="list">
              <TableHeader>
                <TableRow><TableHead>{received ? tr("Agent run") : tr("Test")}</TableHead><TableHead className="extra">{tr("Result")}</TableHead>{!received && <TableHead>{tr("Project")}</TableHead>}<TableHead className="extra text-right">{tr("Steps")}</TableHead><TableHead className="extra text-right">{tr("Time")}</TableHead><TableHead className="extra text-right">{tr("Tokens")}</TableHead><TableHead className="extra">{tr("When")}</TableHead>{received && <TableHead><span className="sr-only">{tr("Actions")}</span></TableHead>}</TableRow>
              </TableHeader>
              <TableBody>
                {found!.map((t) => (
                  <TableRow key={t.id}>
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
        </>
      )}
      {connecting && list && <Connect list={list} onClose={() => setConnecting(false)} />}
      {testing && <NewCase traceId={testing} onClose={() => setTesting(undefined)} />}
    </Page>
  );
}

function Result({ t }: { t: TraceSummary }) {
  if (t.checks.length > 0) return <Status ok={passed(t)} />;
  return t.status === "error" ? <Status ok={false}>{tr("Had an error")}</Status> : <span className="muted">{tr("No errors")}</span>;
}

function Connect({ list, onClose }: { list: TraceSummary[]; onClose: () => void }) {
  const accounts = useConfig()?.accounts;
  const [before] = useState(() => new Set(list.map((t) => t.id)));
  const arrived = list.find((t) => !before.has(t.id));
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
          <p role="status">{arrived ? <><strong>{tr("Trace received.")}</strong> <Link to="/traces/$id" params={{ id: arrived.id }}>{tr("Open it")}</Link></> : before.size > 0 ? tr("Waiting for a new trace…") : tr("Waiting for the first trace…")}</p>
          <ModalClose variant={arrived ? "default" : "outline"}>{tr("Done")}</ModalClose>
        </footer>
      </div>
    </Modal>
  );
}
