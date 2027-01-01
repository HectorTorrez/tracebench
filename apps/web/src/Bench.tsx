import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { adviseError } from "./advice";
import { api, ApiError, type Bench, drafts, modelOf, passed, type PromptFix, type TraceSummary, type Version } from "./api";
import { useConfig } from "./data/account";
import { useBench, useSaveProject } from "./data/projects";
import { useCreateShare } from "./data/shares";
import { PromptEditor } from "./PromptEditor";
import { casesIn, changes, current, isUnstable, outcome, resultRows, type Show, repeatsOf, score, unstable, versionTotals } from "./results";
import { type Run, useRun } from "./run";
import { Failed } from "./Failed";
import { Fixes } from "./Fixes";
import { canRun, Empty, Icon, Modal, ModalClose, ProjectHead, Score, Segments } from "./ui";
import { download, fileName, toCsv } from "./csv";
import { Loading } from "./Loading";
import { matches } from "./text";
import { Trend } from "./Trend";
import { HowToRun } from "./setup/HowToRun";
import { ModelMatrix } from "./ModelMatrix";
import { PromptDiff, Versions } from "./Versions";
import { tr, fromServer, plural } from "./i18n";

const SHOWN = 3;
const NAMED = 3;
const MANY = 9;

function Changed({ bench, kind, runs }: { bench: Bench; kind: "broke" | "fixed" | "unstable"; runs: TraceSummary[] }) {
  if (runs.length === 0) return null;
  const title = (t: TraceSummary) => bench.project.cases.find((c) => c.id === t.caseId)?.title;
  const label = kind === "fixed" ? tr("Fixed: {0}", runs.length) : kind === "broke" ? tr("Broke: {0}", runs.length) : tr("Unstable: {0}", runs.length);
  return (
    <li data-kind={kind}>
      <b><Icon name={kind === "fixed" ? "pass" : "fail"} />{label}</b>
      <span>
        {runs.slice(0, NAMED).map((t, i) => <span key={t.id}>{i > 0 && ", "}<Link to="/traces/$id" params={{ id: t.id }}>{title(t)}</Link></span>)}
        {runs.length > NAMED && ` ${tr("and {0} more", runs.length - NAMED)}`}
      </span>
    </li>
  );
}

const Summary = memo(function Summary({ bench, onCompare }: { bench: Bench; onCompare: (n: number) => void }) {
  const v = bench.versions.at(-1);
  const { cases } = bench.project;
  if (!v || cases.length === 0) return null;
  const pinned = bench.versions.find((o) => o.meta?.pinned && o.id !== v.id);
  const prev = pinned ?? bench.versions.at(-2);
  const ran = current(bench, v);
  const passing = score(bench, v);
  const { broke, fixed } = changes(bench, v, prev);
  const flaky = unstable(bench, v);
  const stale = cases.length - ran.length;
  const worst = broke[0] ?? flaky[0] ?? ran.find((t) => !passed(t));
  const worstStats = worst ? v.stats?.[worst.caseId!] : undefined;
  const best = stale > 0 ? undefined : bench.versions.slice(0, -1)
    .filter((o) => current(bench, o).length === cases.length && score(bench, o) > passing)
    .sort((a, b) => score(bench, b) - score(bench, a))[0];
  return (
    <section className="summary" aria-label={tr("Latest results")}>
      <div>
        {ran.length === 0 ? <p className="big">{tr("The results of v{0} are outdated", v.n)}</p> : (
          <>
            <p className="big"><b>{passing}</b> {tr("of")} {cases.length} {tr("tests pass")} <span>{tr("in v")}{v.n}</span></p>
            <Score passing={passing} current={ran.length} cases={cases.length} />
          </>
        )}
        {ran.length > 0 && (flaky.length > 0 || (prev && broke.length + fixed.length > 0)) && (
          <ul className="verdict">
            {prev && <Changed bench={bench} kind="broke" runs={broke} />}
            {prev && <Changed bench={bench} kind="fixed" runs={fixed} />}
            <Changed bench={bench} kind="unstable" runs={flaky} />
          </ul>
        )}
        {prev && ran.length > 0 && (
          <p className="fine">
            {broke.length + fixed.length > 0 ? tr("Compared with v{0}.", prev.n) : tr("No test changed since v{0}.", prev.n)}{" "}
            <button type="button" className="textlink" onClick={() => onCompare(v.n)}>{tr("See what changed in the prompt")}</button>
          </p>
        )}
      </div>
      <div className="next">
        {stale > 0 && <p>{tr("Without an up-to-date result in v{0}: {1}. Run the tests again to see where you stand.", v.n, plural(stale, "test"))}</p>}
        {worst ? (
            <>
              <p><strong>{cases.find((c) => c.id === worst.caseId)?.title}</strong> {broke.includes(worst) ? tr("worked in v{0} and fails now.", prev?.n) : isUnstable(worstStats) ? tr("is unstable ({0} of {1} passed).", worstStats!.passed, worstStats!.total) : tr("is failing.")}</p>
              <Button asChild variant="outline"><Link to="/traces/$id" params={{ id: worst.id }}>{tr("See what went wrong")}</Link></Button>
            </>
          ) : stale === 0 && <p><strong>{tr("Everything passes.")}</strong> {tr("Add tests for what could still go wrong.")}</p>}
        {best && (
          <p className="fine">
            {tr("v{0} is still the best: {1} of {2} tests pass.", best.n, score(bench, best), cases.length)}{" "}
            <button type="button" className="textlink" onClick={() => onCompare(best.n)}>{tr("Open v{0}", best.n)}</button>
          </p>
        )}
      </div>
      <Trend columns={SHOWN} onPick={onCompare} points={bench.versions.map((o) => {
        const ranO = current(bench, o);
        const items = ranO.map((t) => o.stats?.[t.caseId!] ?? { durationMs: t.durationMs, total: 1, costUsd: t.costUsd });
        const att = items.reduce((n, s) => n + s.total, 0);
        return {
          n: o.n,
          passing: score(bench, o),
          total: ranO.length,
          avgMs: att > 0 ? items.reduce((n, s) => n + s.durationMs, 0) / att : 0,
          costUsd: items.reduce((n, s) => n + s.costUsd, 0),
        };
      })} />
    </section>
  );
});

function Progress({ run, onStopped }: { run: Run; onStopped: () => void }) {
  const { done, total, repeats } = run.running!;
  return (
    <section className="summary" aria-label={tr("Running the tests")}>
      <div>
        <p className="big"><b>{done}</b> {tr("of")} {total} {repeats && repeats > 1 ? tr("runs finished") : tr("tests finished")}</p>
        <div className="progress" role="progressbar" aria-label={tr("Tests finished")} aria-valuemin={0} aria-valuemax={total} aria-valuenow={done}>
          <i style={{ transform: `scaleX(${done / Math.max(total, 1)})` }} />
        </div>
      </div>
      <div className="next">
        <p>{tr("You can leave this page. The run goes on and its results will be here.")}</p>
        <Button type="button" variant="outline" aria-disabled={run.stop.isPending} onClick={() => !run.stop.isPending && run.stop.mutate(undefined, { onSuccess: onStopped })}>{run.stop.isPending ? tr("Stopping…") : tr("Stop the run")}</Button>
      </div>
    </section>
  );
}

export function BenchRoute() {
  const { id } = useParams({ from: "/projects/$id" });
  return <BenchPage key={id} id={id} />;
}

function BenchPage({ id }: { id: string }) {
  const bench = useBench(id);
  if (!bench.data) {
    return bench.error
      ? <Failed title={tr("Couldn't open this project")} error={bench.error} retry={() => void bench.refetch()} />
      : <Loading label={tr("Loading the project…")} />;
  }
  return <Loaded bench={bench.data} />;
}

function Loaded({ bench }: { bench: Bench }) {
  const { project, versions } = bench;
  const { cases } = project;
  const config = useConfig();
  const latest = versions.at(-1);
  const [draft, keepDraft] = useState(() => drafts.get(project.id) ?? null);
  const setDraft = (text: string | null) => {
    if (text === null) drafts.delete(project.id);
    else drafts.set(project.id, text);
    keepDraft(text);
  };
  const text = draft ?? project.prompt;
  const simulated = config?.simulated ?? true;
  const [repeats, setRepeats] = useState(1);
  const pool = config?.accounts ? config?.availableModels : config?.models;
  const availableModels = pool && pool.length > 1 ? pool : undefined;
  const [selectedModel, setSelectedModel] = useState(() => config?.model ?? availableModels?.[0] ?? "");
  const [all, setAll] = useState(false);
  const [comparing, setComparing] = useState<number>();
  const [comparingModels, setComparingModels] = useState(false);
  const [tag, setTag] = useState("");
  const [fixLoading, setFixLoading] = useState(false);
  const [suggestedFix, setSuggestedFix] = useState<PromptFix | null>(null);
  const restored = useRef(false);
  const external = !!project.agentUrl;
  const unsupported = !!config && !canRun(project, config);
  const received = Object.keys(bench.origins).length > 0;
  const outdated = !latest || current(bench, latest).length < cases.length;
  const latestModels = latest ? [...new Set(Object.values(latest.results).map(modelOf))].join(", ") : "";
  const modelChanged = !!availableModels && !!selectedModel && latestModels !== "" && latestModels !== selectedModel;
  const worthRunning = text.trim() !== latest?.text || outdated || !simulated || external || repeats > 1 || modelChanged;
  const ready = !!config && cases.length > 0 && !unsupported && (external || text.trim() !== "") && worthRunning;
  const run = useRun(project.id);
  const shareVersion = useCreateShare({
    onSuccess: (res) => {
      const full = `${location.origin}${res.url}`;
      navigator.clipboard?.writeText(full).then(
        () => toast.success(tr("Share link copied"), { description: full }),
        () => toast(tr("Share link created"), { description: full }),
      );
    },
  });
  const promptTarget = bench.promptFile ?? bench.filePath;
  const promptDirty = draft !== null && draft.trim() !== project.prompt.trim();
  const savePrompt = useSaveProject(project.id, {
    body: (prompt: string) => ({ ...project, prompt }),
    onSuccess: (saved) => {
      if (drafts.get(project.id)?.trim() === saved.prompt.trim()) setDraft(null);
      toast.success(tr("Saved to {0}", promptTarget ?? tr("file")));
    },
  });

  const top = useRef<HTMLDivElement>(null);
  const [said, setSaid] = useState("");
  const seen = useRef({ n: latest?.n, running: !!run.running });
  useEffect(() => {
    const before = seen.current;
    seen.current = { n: latest?.n, running: !!run.running };
    if (!latest || latest.n === before.n) {
      if (run.running && !before.running) setSaid(tr("Running the tests"));
      if (before.running && !run.running && !run.sent && !run.stop.isPending && !run.stop.isSuccess) toast.warning(tr("The run ended without results. Nothing was saved."), { id: "stopped" });
      return;
    }
    if (draft !== null && draft.trim() === latest.text) setDraft(null);
    const { broke, fixed } = changes(bench, latest, versions.at(-2));
    const result = tr("{0} of {1} tests pass in v{2}", score(bench, latest), cases.length, latest.n);
    const verdict = [broke.length > 0 && tr("Broke: {0}", broke.length), fixed.length > 0 && tr("Fixed: {0}", fixed.length)].filter(Boolean).join(". ");
    if (top.current && top.current.getBoundingClientRect().bottom < 0) {
      (broke.length > 0 || score(bench, latest) < cases.length ? toast.warning : toast.success)(result, {
        description: verdict || undefined,
        action: { label: tr("See results"), onClick: () => top.current?.scrollIntoView({ block: "start" }) },
      });
    } else setSaid(`${result}. ${verdict}`);
  }, [latest?.n, run.running]);

  const applyPrompt = (v: Version) => {
    const before = draft;
    setDraft(v.text === project.prompt ? null : v.text);
    restored.current = true;
    toast(tr("The prompt of v{0} is in the editor", v.n), {
      description: tr("Run the tests to save it as a new version."),
      action: before !== null && !versions.some((o) => o.text === before.trim()) ? { label: tr("Undo"), onClick: () => setDraft(before) } : undefined,
    });
  };

  const table = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (table.current) table.current.scrollLeft = table.current.scrollWidth;
  }, [all, latest?.n]);

  const show: Show = useSearch({ from: "/projects/$id" }).show ?? "all";
  const navigate = useNavigate();
  const setShow = (to: Show) => void navigate({ to: "/projects/$id", params: { id: project.id }, search: to === "all" ? {} : { show: to }, replace: true, resetScroll: false });
  const [search, setSearch] = useState("");
  const inShow = useMemo(() => ({ failing: casesIn(bench, "failing"), changed: casesIn(bench, "changed") }), [bench]);
  const showing: Show = show !== "all" && inShow[show].length === 0 ? "all" : show;
  const allTags = useMemo(() => [...new Set(cases.flatMap((c) => c.tags ?? []))].sort(), [cases]);
  const activeTag = tag && allTags.includes(tag) ? tag : "";
  const rows = useMemo(() => (showing === "all" ? cases : inShow[showing])
    .filter((c) => !activeTag || (c.tags ?? []).includes(activeTag))
    .filter((c) => matches(`${c.title} ${c.message} ${c.expect} ${(c.tags ?? []).join(" ")}`, search.trim())), [showing, cases, inShow, activeTag, search]);
  const exportCsv = () => download(fileName(`${project.name} v${latest!.n}`, "csv"), "text/csv;charset=utf-8", `\uFEFF${toCsv(resultRows(bench))}`);

  const pinned = useMemo(() => versions.find((v) => v.meta?.pinned), [versions]);
  const shown = useMemo(() => {
    if (all) return versions;
    const tail = versions.slice(-SHOWN);
    return pinned && !tail.some((v) => v.id === pinned.id) ? [pinned, ...tail] : tail;
  }, [all, versions, pinned]);
  const modelsOf = (v: Version) => [...new Set(Object.values(v.results).map(modelOf))].join(", ");
  const mixed = useMemo(() => new Set(shown.map(modelsOf)).size > 1, [shown]);
  const beforeById = useMemo(() => new Map(versions.map((v, i) => [v.id, versions[i - 1]])), [versions]);
  const before = (v: Version) => beforeById.get(v.id);
  const totalsById = useMemo(() => new Map(shown.map((v) => [v.id, versionTotals(bench, v)])), [bench, shown]);
  const totals = (v: Version) => totalsById.get(v.id)!;
  const latestCostUsd = useMemo(() => {
    if (!latest) return 0;
    const ran = current(bench, latest);
    if (ran.length === 0) return 0;
    const perCase = ran.reduce((sum, t) => {
      const s = latest.stats?.[t.caseId!];
      return sum + (s && s.total > 0 ? s.costUsd / s.total : t.costUsd);
    }, 0);
    return (perCase / ran.length) * cases.length;
  }, [bench, latest, cases.length]);
  const canRunOne = !run.busy && !unsupported && (external || text.trim() !== "");

  return (
    <>
      <ProjectHead id={project.id} name={project.name} filePath={bench.filePath} promptFile={bench.promptFile} />
      {cases.length === 0 && (
        <Empty title={tr("Add the first test")} actions={
          <>
            <Button asChild><Link to="/projects/$id/setup" params={{ id: project.id }} search={{ tab: "cases" }}>{tr("Write a test")}</Link></Button>
            <Button asChild variant="outline"><Link to="/traces">{tr("Create one from a trace")}</Link></Button>
          </>
        }>{tr("A test is a message to your agent and what should happen. With at least one, you can run it here and compare versions of the prompt.")}</Empty>
      )}
      {unsupported && cases.length > 0 && (
        <div className="mb-6 grid justify-items-start gap-3">
          <HowToRun><h2>{tr("Choose what runs these tests")}</h2></HowToRun>
          <Button asChild><Link to="/projects/$id/setup" params={{ id: project.id }} search={{ tab: "settings" }}>{tr("Connect your agent")}</Link></Button>
        </div>
      )}
      <p className="sr-only" role="status">{said}</p>
      <div ref={top} tabIndex={-1} className="outline-none">{run.running ? <Progress run={run} onStopped={() => top.current?.focus({ preventScroll: true })} /> : <Summary bench={bench} onCompare={setComparing} />}</div>
      <div className="bench" hidden={cases.length === 0}>
        <section aria-label={tr("Results by version")} className="panel results">
          {latest && (
            <div className="all-versions">
              {cases.length > 1 && inShow.failing.length + inShow.changed.length > 0 && (
                <Segments
                  label={tr("Tests to show")}
                  value={showing}
                  onChange={setShow}
                  options={[
                    { value: "all" as Show, label: tr("All"), count: cases.length },
                    ...(inShow.failing.length > 0 ? [{ value: "failing" as Show, label: tr("Failing"), count: inShow.failing.length }] : []),
                    ...(inShow.changed.length > 0 ? [{ value: "changed" as Show, label: tr("Changed"), count: inShow.changed.length }] : []),
                  ]}
                />
              )}
              {allTags.length > 0 && (
                <div className="flex flex-wrap items-center gap-1" role="group" aria-label={tr("Filter by tag")}>
                  <Button type="button" variant={activeTag === "" ? "default" : "ghost"} size="xs" onClick={() => setTag("")}>{tr("All tags")}</Button>
                  {allTags.map((t) => (
                    <Button key={t} type="button" variant={activeTag === t ? "default" : "outline"} size="xs" onClick={() => setTag(activeTag === t ? "" : t)}>#{t}</Button>
                  ))}
                </div>
              )}
              {cases.length >= MANY && <Input type="search" className="h-8 max-w-52" aria-label={tr("Search tests")} placeholder={tr("Search tests")} value={search} onChange={(e) => setSearch(e.target.value)} />}
              <span className="ml-auto" />
              {activeTag && rows.length > 0 && rows.length < cases.length && !unsupported && (external || text.trim() !== "") && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={run.busy}
                  onClick={() => run.start(text, repeats, !external && availableModels ? selectedModel : undefined, rows.map((c) => c.id))}
                >
                  {tr("Run #{0} ({1})", activeTag, rows.length)}
                </Button>
              )}
              {!external && availableModels && availableModels.length > 1 && (
                <Button type="button" variant="outline" size="sm" disabled={run.busy} onClick={() => setComparingModels(true)}>
                  {tr("Compare models")}
                </Button>
              )}
              {inShow.failing.length > 0 && inShow.failing.length < cases.length && !unsupported && (external || text.trim() !== "") && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={run.busy}
                  onClick={() => run.start(text, repeats, !external && availableModels ? selectedModel : undefined, inShow.failing.map((c) => c.id))}
                >
                  {tr("Run failing ({0})", inShow.failing.length)}
                </Button>
              )}
              <Button type="button" variant="ghost" size="sm" loading={shareVersion.isPending} onClick={() => shareVersion.mutate({ kind: "version", targetId: String(latest.id), projectId: project.id })}>
                <Icon name="share" /> {tr("Share v{0}", latest.n)}
              </Button>
              {versions.length > 1 && <Button type="button" variant="ghost" size="sm" onClick={() => setComparing(latest.n)}>{tr("Compare versions")}</Button>}
              {versions.length > SHOWN && <Button type="button" variant="ghost" size="sm" onClick={() => setAll(!all)}>{all ? tr("Show only the latest versions") : tr("Show all {0} versions", versions.length)}</Button>}
              <Button type="button" variant="ghost" size="icon-sm" aria-label={tr("Export CSV")} title={tr("Export CSV")} onClick={exportCsv}><Icon name="download" /></Button>
            </div>
          )}
          <div className="scroll" ref={table}>
          <table className="matrix">
            <thead>
              <tr>
                <th scope="col">{tr("Test")}</th>
                {received && <th scope="col" title={tr("The run each test was made from, scored with its checks")}>{tr("Original")}</th>}
                {shown.map((v) => {
                  const rep = repeatsOf(v);
                  const ciTag = v.meta?.pr ? `PR #${v.meta.pr}` : v.meta?.branch ? v.meta.branch : "";
                  const about = [v.meta?.pinned && tr("baseline"), v.meta?.label, v === latest && tr("latest"), rep > 1 && `${rep}×`, ciTag].filter(Boolean);
                  return (
                    <th scope="col" key={v.id}>
                      <button type="button" onClick={() => setComparing(v.n)}><span>v{v.n}</span>{about.map((text, i) => <small key={i}>{text}</small>)}<span className="sr-only">, {tr("see its prompt and compare")}</span></button>
                    </th>
                  );
                })}
              </tr>
            </thead>
            <tbody>
              {rows.length === 0 && <tr><td colSpan={99}><p className="notice" role="status">{tr("Nothing matches that search.")}</p></td></tr>}
              {rows.map((c) => (
                <tr key={c.id}>
                  <th scope="row" title={c.expect || undefined}>
                    <div className="flex items-center justify-between gap-2">
                      <div>
                        <span>{c.title}</span>
                        {!!c.tags?.length && (
                          <div className="flex flex-wrap gap-1 mt-0.5">
                            {c.tags.map((t) => <small key={t} className="opacity-65">#{t}</small>)}
                          </div>
                        )}
                      </div>
                      {canRunOne && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          className="h-6 w-6 shrink-0 opacity-60 hover:opacity-100"
                          title={tr("Run this test")}
                          aria-label={tr("Run {0}", c.title)}
                          onClick={() => run.start(text, repeats, !external && availableModels ? selectedModel : undefined, [c.id])}
                        >
                          <Icon name="play" />
                        </Button>
                      )}
                    </div>
                  </th>
                  {received && <td><Origin trace={bench.origins[c.id]} title={c.title} /></td>}
                  {shown.map((v) => {
                    const t = v.results[c.id];
                    if (!t) return <td key={v.id}><span className="cell none">{tr("Not run")}</span></td>;
                    const s = v.stats?.[c.id];
                    const multi = !!s && s.total > 1;
                    const flaky = isUnstable(s);
                    const ok = passed(t);
                    const old = t.setupKey !== bench.keys[c.id];
                    const kind = outcome(before(v)?.results[c.id], t);
                    const diff = kind === "broke" || kind === "fixed" ? kind : null;
                    const why = t.checks.find((k) => !k.pass);
                    const tallyText = multi ? `${tr("{0} of {1} passed", s.passed, s.total)}${flaky ? ` (${tr("unstable")})` : ""}. ` : "";
                    const cellLabel = old ? tr("Outdated") : multi ? `${s.passed}/${s.total}` : diff === "broke" ? tr("Broke") : diff === "fixed" ? tr("Fixed") : ok ? tr("Pass") : tr("Fail");
                    return (
                      <td key={v.id}>
                        <Link
                          to="/traces/$id"
                          params={{ id: t.id }}
                          className="cell"
                          data-ok={ok}
                          data-diff={diff ?? undefined}
                          data-unstable={flaky || undefined}
                          data-old={old || undefined}
                          title={`${old ? `${tr("Ran before you edited this test or the tools.")} ` : ""}${tallyText}${why ? `${fromServer(why.label)}: ${fromServer(why.got)}` : tr("All checks pass")}`}
                          aria-label={`${c.title}, v${v.n}: ${multi ? tr("{0} of {1} passed", s.passed, s.total) : ok ? tr("Pass") : tr("Fail")}${flaky ? `, ${tr("unstable")}` : ""}${diff ? `, ${diff === "fixed" ? tr("Fixed") : tr("Broke")}` : ""}${old ? `, ${tr("Outdated")}` : ""}`}
                        >
                          <Icon name={ok ? "pass" : "fail"} />{cellLabel}
                        </Link>
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
            <tfoot hidden={!latest}>
              <tr>
                <th scope="row">{tr("Passing")}</th>{received && <td />}
                {shown.map((v) => <td key={v.id}>{totals(v).ran > 0 ? `${totals(v).score}/${totals(v).ran}` : "–"}</td>)}
              </tr>
              {mixed && (
                <tr>
                  <th scope="row">{tr("Model")}</th>{received && <td />}
                  {shown.map((v) => <td key={v.id}>{modelsOf(v).replace(" (simulated)", "").replaceAll("claude-", "")}</td>)}
                </tr>
              )}
              <tr>
                <th scope="row">{tr("Average time per test")}</th>{received && <td />}
                {shown.map((v) => <td key={v.id}>{totals(v).time}</td>)}
              </tr>
              {shown.some((v) => totals(v).cost) && (
                <tr>
                  <th scope="row">{tr("Total cost")}</th>{received && <td />}
                  {shown.map((v) => <td key={v.id}>{totals(v).cost}</td>)}
                </tr>
              )}
            </tfoot>
          </table>
          </div>
        </section>

        <aside className="panel" aria-label={external ? tr("Run your agent") : tr("Prompt")}>
          <header>
            <h2>{external ? tr("Run your agent") : tr("Prompt")}</h2>
            <div className="row">
              {!external && !simulated && inShow.failing.length > 0 && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={fixLoading || run.busy}
                  onClick={async () => {
                    setFixLoading(true);
                    try {
                      setSuggestedFix(await api.suggestFix(project.id, text));
                    } catch (e) {
                      toast.error(e instanceof Error ? e.message : tr("Couldn't suggest a prompt fix"));
                    } finally {
                      setFixLoading(false);
                    }
                  }}
                >
                  <Icon name="suggest" /> {fixLoading ? tr("Thinking…") : tr("Suggest prompt fix")}
                </Button>
              )}
              {bench.filePath && promptDirty && text.trim() !== "" && (
                <Button type="button" variant="outline" size="sm" disabled={savePrompt.isPending} onClick={() => savePrompt.mutate(text)}>
                  {savePrompt.isPending ? tr("Saving…") : tr("Save to file")}
                </Button>
              )}
              {draft !== null && draft.trim() !== latest?.text && <Button type="button" variant="ghost" size="sm" onClick={() => setDraft(null)}>{tr("Discard changes")}</Button>}
            </div>
          </header>
          {external && <p className="fine">{tr("Sends every test to {0}. Its tools run for real.", project.agentUrl)}</p>}
          {!external && promptTarget && <p className="fine">{tr("Running the tests also saves the prompt to {0}.", promptTarget)}</p>}
          <PromptEditor
            label={external ? tr("Prompt to send with each test (optional)") : tr("Prompt")}
            titled={!external}
            example={external ? undefined : project.example}
            value={text}
            onChange={setDraft}
            onRun={() => run.start(text, repeats, !external && availableModels ? selectedModel : undefined)}
            canRun={ready}
            busy={run.busy}
            repeats={repeats}
            onRepeats={setRepeats}
            model={!external && availableModels ? selectedModel : undefined}
            models={!external ? availableModels : undefined}
            onModel={!external && availableModels ? setSelectedModel : undefined}
            error={run.busy || !run.error ? undefined : <>{run.error.message}{external && <> <Link to="/projects/$id/setup" params={{ id: project.id }} search={{ tab: "settings" }}>{tr("Check the agent's settings")}</Link></>}</>}
            action={run.running ? tr("Running, {0} of {1}", run.running.done, run.running.total) : run.busy ? tr("Running…") : worthRunning ? (repeats > 1 ? tr("Run {0} ({1}×)", plural(cases.length, "test"), repeats) : tr("Run {0}", plural(cases.length, "test"))) : tr("No changes to run")}
          />
          {!run.busy && run.error instanceof ApiError && <Fixes list={adviseError(run.error.reason, config?.accounts)} />}
          {!external && !unsupported && simulated && repeats > 1 && (
            <p className="fine">{tr("The simulated model always answers the same, so repeating tests won't find instability.")}</p>
          )}
          {!external && !simulated && (
            <p className="fine">
              {repeats > 1
                ? latestCostUsd > 0
                  ? tr("About {0} calls (~${1}) using {2}.", cases.length * repeats, (latestCostUsd * repeats).toFixed(4), selectedModel || config?.model)
                  : tr("Runs {0} calls using {1}, which may cost money.", cases.length * repeats, selectedModel || config?.model)
                : tr("Each run calls {0}, which may cost money.", selectedModel || config?.model)}
            </p>
          )}
        </aside>
      </div>
      {comparing !== undefined && <Versions bench={bench} n={comparing} editing={text} onUse={applyPrompt} onClose={() => {
        setComparing(undefined);
        if (restored.current) document.getElementById("prompt")?.focus();
        restored.current = false;
      }} />}
      {comparingModels && availableModels && (
        <ModelMatrix
          bench={bench}
          prompt={text}
          models={availableModels}
          caseIds={activeTag ? rows.map((c) => c.id) : undefined}
          onClose={() => setComparingModels(false)}
        />
      )}
      {suggestedFix && (
        <Modal wide title={tr("Suggested prompt fix")} onClose={() => setSuggestedFix(null)}>
          <div className="form">
            {suggestedFix.summary && <p>{suggestedFix.summary}</p>}
            <PromptDiff from={text} to={suggestedFix.prompt} />
            <footer>
              <ModalClose variant="outline">{tr("Cancel")}</ModalClose>
              <Button type="button" onClick={() => {
                setDraft(suggestedFix.prompt);
                setSuggestedFix(null);
                toast.success(tr("Suggested prompt loaded into editor"), { description: tr("Review the diff and run the tests to verify.") });
              }}>{tr("Apply to editor")}</Button>
            </footer>
          </div>
        </Modal>
      )}
    </>
  );
}

function Origin({ trace, title }: { trace?: TraceSummary; title: string }) {
  if (!trace) return null;
  const ok = passed(trace);
  const why = trace.checks.find((k) => !k.pass);
  return (
    <Link
      to="/traces/$id"
      params={{ id: trace.id }}
      className="cell"
      data-ok={ok}
      title={why ? `${fromServer(why.label)}: ${fromServer(why.got)}` : tr("The checks pass on the received trace, so they don't catch what went wrong")}
      aria-label={tr("{0}, received trace: {1}", title, ok ? tr("Pass") : tr("Fail"))}
    >
      <Icon name={ok ? "pass" : "fail"} />{ok ? tr("Pass") : tr("Fail")}
    </Link>
  );
}
