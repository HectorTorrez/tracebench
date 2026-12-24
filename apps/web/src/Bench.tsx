import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { api, type Bench, drafts, modelOf, passed, type TraceSummary, useConfig, type Version } from "./api";
import { PromptEditor } from "./PromptEditor";
import { casesIn, changes, current, isUnstable, outcome, resultRows, type Show, repeatsOf, score, unstable, versionTotals } from "./results";
import { type Run, useBench, useRun } from "./run";
import { Failed } from "./Failed";
import { canRun, Empty, Icon, ProjectHead, Score, Segments } from "./ui";
import { download, fileName, toCsv } from "./csv";
import { Loading } from "./Loading";
import { matches } from "./text";
import { Trend } from "./Trend";
import { HowToRun } from "./setup/HowToRun";
import { Versions } from "./Versions";
import { tr, fromServer, plural } from "./i18n";

const SHOWN = 3;
const NAMED = 3;
/** From how many tests a search is worth its place. */
const MANY = 9;

/** The tests that changed for one reason, as links to their runs. */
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

/** Where the project stands and the one thing worth doing next. */
function Summary({ bench, onCompare }: { bench: Bench; onCompare: (n: number) => void }) {
  const v = bench.versions.at(-1);
  const { cases } = bench.project;
  if (!v || cases.length === 0) return null;
  const prev = bench.versions.at(-2);
  const ran = current(bench, v);
  const passing = score(bench, v);
  const { broke, fixed } = changes(bench, v, prev);
  const flaky = unstable(bench, v);
  const stale = cases.length - ran.length;
  const worst = broke[0] ?? flaky[0] ?? ran.find((t) => !passed(t));
  const worstStats = worst ? v.stats?.[worst.caseId!] : undefined;
  // Only versions with every result up to date can be better than the latest.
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
      <Trend onPick={onCompare} points={bench.versions.map((o) => ({ n: o.n, passing: score(bench, o), total: current(bench, o).length }))} />
    </section>
  );
}

/** Takes the place of the summary while the tests run. */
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
  // A refetch that fails keeps what is on the page.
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
  const availableModels = !config?.accounts && config?.models && config.models.length > 1 ? config.models : undefined;
  const [selectedModel, setSelectedModel] = useState(() => availableModels?.[0] ?? config?.model ?? "");
  const [all, setAll] = useState(false);
  const [comparing, setComparing] = useState<number>();
  const restored = useRef(false);
  const external = !!project.agentUrl;
  const unsupported = !!config && !canRun(project, config);
  const received = Object.keys(bench.origins).length > 0;
  // The simulated model always answers the same, so repeating a run is only useful after a change.
  const outdated = !latest || current(bench, latest).length < cases.length;
  const latestModels = latest ? [...new Set(Object.values(latest.results).map(modelOf))].join(", ") : "";
  const modelChanged = !!availableModels && !!selectedModel && latestModels !== "" && latestModels !== selectedModel;
  const worthRunning = text.trim() !== latest?.text || outdated || !simulated || external || repeats > 1 || modelChanged;
  const ready = !!config && cases.length > 0 && !unsupported && (external || text.trim() !== "") && worthRunning;
  const run = useRun(project.id);
  const client = useQueryClient();
  const promptTarget = bench.promptFile ?? bench.filePath;
  const promptDirty = draft !== null && draft.trim() !== project.prompt.trim();
  const savePrompt = useMutation({
    mutationFn: (nextText: string) => api.saveProject({ ...project, prompt: nextText }),
    onSuccess: async (saved) => {
      if (drafts.get(project.id)?.trim() === saved.prompt.trim()) setDraft(null);
      await client.invalidateQueries({ queryKey: ["project", project.id] });
      toast.success(tr("Saved to {0}", promptTarget ?? tr("file")));
    },
  });

  const top = useRef<HTMLDivElement>(null);
  const [said, setSaid] = useState("");
  // Also hears of runs started before a reload or in another tab.
  const seen = useRef({ n: latest?.n, running: !!run.running });
  useEffect(() => {
    const before = seen.current;
    seen.current = { n: latest?.n, running: !!run.running };
    if (!latest || latest.n === before.n) {
      if (run.running && !before.running) setSaid(tr("Running the tests"));
      // Whoever sent the run or stopped it already hears about it.
      if (before.running && !run.running && !run.sent && !run.stop.isPending && !run.stop.isSuccess) toast.warning(tr("The run ended without results. Nothing was saved."), { id: "stopped" });
      return;
    }
    if (draft !== null && draft.trim() === latest.text) setDraft(null);
    const { broke, fixed } = changes(bench, latest, versions.at(-2));
    const result = tr("{0} of {1} tests pass in v{2}", score(bench, latest), cases.length, latest.n);
    const verdict = [broke.length > 0 && tr("Broke: {0}", broke.length), fixed.length > 0 && tr("Fixed: {0}", fixed.length)].filter(Boolean).join(". ");
    // The summary shows it, unless it is out of sight, as on a phone.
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
      // Only what was never saved can be lost.
      action: before !== null && !versions.some((o) => o.text === before.trim()) ? { label: tr("Undo"), onClick: () => setDraft(before) } : undefined,
    });
  };

  const table = useRef<HTMLDivElement>(null);
  // The latest version is the last column, so the table opens there.
  useLayoutEffect(() => {
    if (table.current) table.current.scrollLeft = table.current.scrollWidth;
  }, [all, latest?.n]);

  const [show, setShow] = useState<Show>("all");
  const [search, setSearch] = useState("");
  const inShow = useMemo(() => ({ failing: casesIn(bench, "failing"), changed: casesIn(bench, "changed") }), [bench]);
  // A filter that ran out of tests, such as after a run that fixed them, shows them all again.
  const showing: Show = show !== "all" && inShow[show].length === 0 ? "all" : show;
  const rows = (showing === "all" ? cases : inShow[showing]).filter((c) => matches(`${c.title} ${c.message} ${c.expect}`, search.trim()));
  const exportCsv = () => download(fileName(`${project.name} v${latest!.n}`, "csv"), "text/csv;charset=utf-8", `\uFEFF${toCsv(resultRows(bench))}`);

  const shown = all ? versions : versions.slice(-SHOWN);
  const modelsOf = (v: Version) => [...new Set(Object.values(v.results).map(modelOf))].join(", ");
  const mixed = new Set(shown.map(modelsOf)).size > 1;
  const before = (v: Version) => versions[versions.indexOf(v) - 1];
  const totals = (v: Version) => versionTotals(bench, v);

  return (
    <>
      <ProjectHead {...project} cases={cases.length} tools={project.tools.length} filePath={bench.filePath} promptFile={bench.promptFile} />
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
      {/* The Stop button goes away with the run, so the focus needs somewhere to stay. */}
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
              {cases.length >= MANY && <Input type="search" className="h-8 max-w-52" aria-label={tr("Search tests")} placeholder={tr("Search tests")} value={search} onChange={(e) => setSearch(e.target.value)} />}
              <span className="ml-auto" />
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
                  const shortModel = mixed ? modelsOf(v).replace(" (simulated)", "").replaceAll("claude-", "") : "";
                  const ciTag = v.meta?.pr ? `PR #${v.meta.pr}` : v.meta?.branch ? v.meta.branch : "";
                  const sub = [v === latest && tr("latest"), rep > 1 && `${rep}×`, shortModel, ciTag].filter(Boolean).join(" · ");
                  return (
                    <th scope="col" key={v.id}>
                      <button type="button" onClick={() => setComparing(v.n)}><span>v{v.n}</span>{sub && <small>{sub}</small>}<span className="sr-only">, {tr("see its prompt and compare")}</span></button>
                    </th>
                  );
                })}
              </tr>
            </thead>
            <tbody>
              {rows.length === 0 && <tr><td colSpan={99}><p className="notice" role="status">{tr("Nothing matches that search.")}</p></td></tr>}
              {rows.map((c) => (
                <tr key={c.id}>
                  <th scope="row">
                    {c.title}
                    {c.expect && <small title={c.expect}>{c.expect}</small>}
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
              {bench.filePath && promptDirty && text.trim() !== "" && (
                <Button type="button" variant="outline" size="sm" disabled={savePrompt.isPending} onClick={() => savePrompt.mutate(text)}>
                  {savePrompt.isPending ? tr("Saving…") : tr("Save to file")}
                </Button>
              )}
              {draft !== null && draft.trim() !== latest?.text && <Button type="button" variant="ghost" size="sm" onClick={() => setDraft(null)}>{tr("Discard changes")}</Button>}
            </div>
          </header>
          <p className="fine">{external
            ? tr("Sends every test to {0}. Its tools run for real.", project.agentUrl)
            : bench.filePath
              ? latest ? tr("Edit it and run the tests to save v{0} and update {1}.", latest.n + 1, promptTarget!) : tr("Run the tests to save v1 and update {0}.", promptTarget!)
              : latest ? tr("Edit it and run the tests. The result is saved as v{0}, next to the others.", latest.n + 1) : tr("Run the tests to save it as v1.")}</p>
          <PromptEditor
            label={external ? tr("Prompt to send with each test (optional)") : tr("System prompt")}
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
          {!external && !unsupported && simulated && repeats > 1 && (
            <p className="fine">{tr("The simulated model always answers the same, so repeating tests won't find instability.")}</p>
          )}
          {!external && !unsupported && (
            <p className="fine">{simulated
              ? tr("The simulated model is free and always answers the same. Its times and costs are estimates.")
              : tr("Each run calls {0} and costs real money. Its answers vary, so a test can pass once and fail the next time.", config?.model)}</p>
          )}
        </aside>
      </div>
      {comparing !== undefined && <Versions bench={bench} n={comparing} editing={text} onUse={applyPrompt} onClose={() => {
        setComparing(undefined);
        if (restored.current) document.getElementById("prompt")?.focus();
        restored.current = false;
      }} />}
    </>
  );
}

/** How the received trace behind a case does with the case's checks. */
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
