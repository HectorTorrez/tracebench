import { Link, useParams, useRouter, useSearch } from "@tanstack/react-router";
import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { adviseError, adviseTrace } from "./advice";
import { ApiError, cost, count, drafts, modelOf, ms, passed, type Span, type Tool, type Trace } from "./api";
import { NewCase } from "./NewCase";
import { PromptEditor } from "./PromptEditor";
import { changes, current, isUnstable } from "./results";
import { useConfig } from "./data/account";
import { useBench, useProject } from "./data/projects";
import { useCreateShare } from "./data/shares";
import { useDeleteTraces, useForkTrace, useTrace } from "./data/traces";
import { useRun } from "./run";
import { Failed } from "./Failed";
import { Fixes } from "./Fixes";
import { Loading } from "./Loading";
import { HowToRun } from "./setup/HowToRun";
import { type Decision, describe, firstStep, parse, pretty, StepIcon } from "./step";
import { confirm, Icon, Status } from "./ui";
import { PromptDiff } from "./Versions";
import { tr, fromServer, lang } from "./i18n";

type Message = { role: string; name?: string; content: string };

function partText(v: unknown): string {
  if (typeof v === "string") return v;
  if (!Array.isArray(v)) return "";
  return v
    .filter((p): p is { type?: string; text?: string; content?: string } => !!p && typeof p === "object")
    .filter((p) => !p.type || p.type === "text" || p.type === "input_text" || p.type === "output_text")
    .map((p) => (typeof p.text === "string" ? p.text : typeof p.content === "string" ? p.content : ""))
    .filter(Boolean)
    .join("\n");
}

function spanSystemPrompt(span: Span): string {
  const raw = span.attrs?.["gen_ai.system_instructions"];
  if (raw) {
    const parsed = parse<unknown>(raw);
    const text = (parsed !== null ? partText(parsed) : raw).trim();
    if (text) return text;
  }
  const input = parse<unknown>(span.input);
  const list = Array.isArray(input) ? input : (input && typeof input === "object" && "messages" in input && Array.isArray((input as { messages: unknown }).messages) ? (input as { messages: unknown[] }).messages : []);
  for (const m of list) {
    if (!m || typeof m !== "object") continue;
    const msg = m as { role?: string; content?: unknown; parts?: unknown };
    if (msg.role === "system" || msg.role === "developer") {
      const text = (partText(msg.content) || partText(msg.parts)).trim();
      if (text) return text;
    }
  }
  return "";
}

function receivedPrompt(trace: Trace, span?: Span): string {
  if (span) {
    const p = spanSystemPrompt(span);
    if (p) return p;
  }
  for (const s of trace.spans) {
    if (s.kind === "llm" || s.kind === "agent") {
      const p = spanSystemPrompt(s);
      if (p) return p;
    }
  }
  return "";
}

const canForkReceived = (span: Span) => span.kind === "llm" && span.input.trim() !== "";

function depths(spans: Span[]) {
  const byId = new Map(spans.map((s) => [s.id, s]));
  return new Map(spans.map((s) => {
    let d = 0;
    for (let p = byId.get(s.parentId); p && d < 12; p = byId.get(p.parentId)) d++;
    return [s.id, d];
  }));
}

function culpritOf({ checks, spans }: Trace) {
  const blamed = checks.find((c) => !c.pass && c.spanId)?.spanId;
  if (blamed) return blamed;
  const errors = spans.filter((s) => s.status === "error");
  return errors.find((e) => !errors.some((s) => s.parentId === e.id))?.id;
}

const oneColumn = matchMedia("(max-width: 1080px)");
const useOneColumn = () => useSyncExternalStore((changed) => {
  oneColumn.addEventListener("change", changed);
  return () => oneColumn.removeEventListener("change", changed);
}, () => oneColumn.matches);

let arrived = "";

export function ReplayRoute() {
  const { id } = useParams({ from: "/traces/$id" });
  return <ReplayPage key={id} id={id} />;
}

function ReplayPage({ id }: { id: string }) {
  const trace = useTrace(id);
  if (!trace.data) {
    return trace.error
      ? <Failed title={tr("Couldn't open this trace")} error={trace.error} retry={() => void trace.refetch()} />
      : <Loading label={tr("Loading the trace…")} />;
  }
  return <Replay trace={trace.data} />;
}

function Replay({ trace }: { trace: Trace }) {
  const { spans } = trace;
  const demo = trace.source === "demo";
  const first = firstStep(trace);
  const last = spans.length - 1;
  const culprit = culpritOf(trace);
  const asked = useSearch({ from: "/traces/$id" }).step;
  const [stepId, setStepId] = useState(() => {
    if (spans.some((s) => s.id === asked)) return asked;
    if (trace.forkedFrom) return spans.find((s) => s.kind === "llm" && !s.inherited)?.id;
    return culprit;
  });
  const step = Math.max(spans.findIndex((s) => s.id === stepId), first);
  const span = spans[step];
  const [playing, setPlaying] = useState(false);
  const [testing, setTesting] = useState(false);
  const share = useCreateShare({
    onSuccess: (res) => {
      const full = `${location.origin}${res.url}`;
      navigator.clipboard?.writeText(full).then(
        () => toast.success(tr("Share link copied"), { description: full }),
        () => toast(tr("Share link created"), { description: full }),
      );
    },
  });
  const bench = useProject(trace.projectId).data;
  const ver = bench?.versions.find((v) => v.id === trace.promptId);
  const version = ver?.n;
  const stats = trace.caseId ? ver?.stats?.[trace.caseId] : undefined;
  const attempts = stats?.attempts && stats.attempts.length > 1 ? stats.attempts : undefined;
  const depth = useMemo(() => depths(spans), [spans]);
  const accounts = useConfig()?.accounts;
  const fixes = useMemo(() => adviseTrace(trace, accounts), [trace, accounts, lang]);
  const inline = useOneColumn();
  const router = useRouter();
  const fork = useFork(trace, span?.id);
  const remove = useDeleteTraces({
    onSuccess: async () => {
      toast.success(tr("Trace deleted"), { description: trace.name || undefined });
      await (trace.forkedFrom ? router.navigate({ to: "/traces/$id", params: { id: trace.forkedFrom } }) : router.navigate({ to: "/traces" }));
    },
  });

  const list = useRef<HTMLOListElement>(null);
  const tapped = useRef<number | null>(null);
  const [wanted, setWanted] = useState(0);
  const shown = useRef(spans.some((s) => s.id === asked) ? "" : `${span?.id} 0`);
  useLayoutEffect(() => {
    const now = `${span?.id} ${wanted}`;
    if (shown.current === now) return;
    shown.current = now;
    const row = list.current?.querySelector<HTMLElement>("[aria-current=step]");
    if (!row) return;
    if (document.activeElement?.matches(".waterfall button[data-kind]")) row.focus({ preventScroll: true });
    if (!inline) row.scrollIntoView({ block: "nearest" });
    else {
      if (tapped.current !== null) scrollBy(0, row.getBoundingClientRect().top - tapped.current);
      if (tapped.current === null || row.getBoundingClientRect().bottom > innerHeight * 0.6) row.scrollIntoView({ block: "start" });
    }
    tapped.current = null;
  }, [span?.id, wanted, inline]);

  const moved = useRef(false);
  useEffect(() => {
    if (!moved.current || !span) return;
    const t = setTimeout(() => void router.navigate({ to: "/traces/$id", params: { id: trace.id }, search: { step: span.id }, replace: true, resetScroll: false }), 300);
    return () => clearTimeout(t);
  }, [span?.id]);

  const select = (to: number) => {
    moved.current = true;
    setStepId(spans[Math.min(last, Math.max(first, to))]?.id);
  };
  const go = (to: number) => {
    setPlaying(false);
    select(to);
  };
  const jump = (to: number) => {
    go(to);
    setWanted((n) => n + 1);
  };
  const addRule = (rule: string) => {
    if (!bench) return;
    const { id, prompt } = bench.project;
    const text = drafts.get(id) ?? prompt;
    if (!text.includes(rule)) drafts.set(id, `${text.trimEnd()}\n${rule}`.trimStart());
    toast(tr("The rule is in the prompt"), { description: tr("Review it and run the tests to see if it fixes the failure.") });
    void router.navigate({ to: "/projects/$id", params: { id } });
  };
  const toggle = () => {
    if (!playing && step >= last) select(first);
    setPlaying(!playing);
  };

  useEffect(() => {
    if (!playing) return;
    if (step >= last) {
      setPlaying(false);
      return;
    }
    const t = setTimeout(() => select(step + 1), 750);
    return () => clearTimeout(t);
  }, [playing, step, last]);

  const keyActions = useRef({ go, toggle, step });
  keyActions.current = { go, toggle, step };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement;
      if (e.metaKey || e.ctrlKey || e.altKey || el.closest("textarea, input, select, button, a, summary, [role=dialog], [role=alertdialog], [role=listbox], [data-sonner-toaster]")) {
        if (!el.matches(".waterfall button[data-kind]") || !e.key.startsWith("Arrow") || e.metaKey || e.ctrlKey || e.altKey) return;
      }
      const cur = keyActions.current;
      if (e.key === "ArrowRight" || e.key === "ArrowDown") cur.go(cur.step + 1);
      else if (e.key === "ArrowLeft" || e.key === "ArrowUp") cur.go(cur.step - 1);
      else if (e.key === " ") cur.toggle();
      else return;
      e.preventDefault();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const spanDescriptions = useMemo(() => new Map(spans.map((s) => [s.id, describe(s, demo)])), [spans, demo]);

  if (!span) return <p className="notice">{tr("This trace has no steps yet.")}</p>;
  const inspector = <Inspector key={span.id} trace={trace} span={span} fork={fork} />;
  const total = Math.max(trace.durationMs, 1);

  return (
    <>
      <header className="page-head">
        <div>
          <p className="crumb">
            {trace.projectId ? <Link to="/projects/$id" params={{ id: trace.projectId }}>{bench?.project.name ?? tr("Project")}</Link> : <Link to="/traces">{tr("Traces")}</Link>}
            {trace.forkedFrom && <Link to="/traces/$id" params={{ id: trace.forkedFrom }}>{tr("Original run")}</Link>}
          </p>
          <h1 className="line-clamp-4" title={trace.name}>{trace.name || tr("Unnamed run")}</h1>
          <p className="facts">
            {trace.checks.length > 0 ? <Status ok={passed(trace)} /> : trace.status === "error" && <Status ok={false}>{tr("Had an error")}</Status>}
            {version !== undefined && <span>{tr("Test run in v{0}", version)}</span>}
            {trace.attempt && attempts && <span>{tr("Attempt {0} of {1}", trace.attempt, attempts.length)}</span>}
            {demo && !modelOf(trace).endsWith(" (simulated)") && <span>{fromServer(modelOf(trace))}</span>}
            <span>{ms(trace.durationMs)}</span>
            {trace.tokensIn + trace.tokensOut > 0 && <span>{count(trace.tokensIn + trace.tokensOut)} {tr("tokens")}</span>}
            {cost([trace]) && <span>{cost([trace])}</span>}
          </p>
        </div>
        <div className="actions">
          {!trace.promptId && (
            <Button type="button" variant="ghost" size="icon" aria-label={tr("Delete this trace")} title={tr("Delete this trace")} disabled={remove.isPending} onClick={async () => {
              if (await confirm({ title: tr("Delete this trace"), text: tr("Its shared link stops working. Tests made from it stay. This can't be undone."), action: tr("Delete"), danger: true })) remove.mutate([trace.id]);
            }}><Icon name="trash" /></Button>
          )}
          <Button type="button" variant="outline" disabled={share.isPending} onClick={() => share.mutate({ kind: "trace", targetId: trace.id })}>
            <Icon name="share" /> {share.isPending ? tr("Sharing…") : tr("Share")}
          </Button>
          {!demo && <Button type="button" variant={fork.text === null ? "default" : "outline"} onClick={() => setTesting(true)}>{tr("Create a test from this run")}</Button>}
        </div>
      </header>
      {testing && <NewCase traceId={trace.id} onClose={() => setTesting(false)} />}

      {attempts && stats && (
        <nav className="attempts" aria-label={tr("Attempts ({0} of {1} passed)", stats.passed, stats.total)}>
          <span className="fine">
            {tr("Attempts ({0} of {1} passed)", stats.passed, stats.total)}
            {isUnstable(stats) && <b className="warn">{tr("unstable")}</b>}
          </span>
          <div className="attempts-list">
            {attempts.map((a, i) => (
              <Link
                key={a.id}
                to="/traces/$id"
                params={{ id: a.id }}
                className="attempt"
                data-ok={a.pass}
                aria-current={a.id === trace.id ? "page" : undefined}
                title={a.failed ? `${fromServer(a.failed.label)}: ${fromServer(a.failed.got)}` : tr("All checks pass")}
                aria-label={tr("Attempt {0}: {1}", i + 1, a.pass ? tr("Pass") : tr("Fail"))}
              >
                <Icon name={a.pass ? "pass" : "fail"} />#{i + 1}
              </Link>
            ))}
          </div>
        </nav>
      )}

      {trace.forkedFrom && <Comparison key={trace.id} fork={trace} />}
      {(trace.checks.length > 0 || (demo && spans[0])) && (
        <div className="brief">
          {demo && spans[0] && (
            <section>
              <h2>{tr("Message to the agent")}</h2>
              <blockquote>{spans[0].input}</blockquote>
            </section>
          )}
          {trace.checks.length > 0 && (
            <section>
              <h2>{tr("What should happen")}</h2>
              <ul className="checks">
                {trace.checks.map((c, i) => (
                  <li key={i} data-ok={c.pass}>
                    <Icon name={c.pass ? "pass" : "fail"} />
                    <div>
                      {fromServer(c.label)}<span className="sr-only">{c.pass ? tr(": passed") : tr(": failed")}</span>
                      {(!c.pass || c.kind === "judge" || c.label.startsWith("Judge:")) && c.got && <p>{fromServer(c.got)}</p>}
                    </div>
                    {!c.pass && c.spanId && (
                      <Button type="button" variant="outline" size="xs" onClick={() => jump(spans.findIndex((s) => s.id === c.spanId))}>{tr("Go to step")}</Button>
                    )}
                  </li>
                ))}
              </ul>
            </section>
          )}
        </div>
      )}

      <Fixes list={fixes} onAdd={bench ? addRule : undefined} />

      <div className="replay">
        <section aria-label={tr("Steps")} className="panel">
          <header>
            <h2>{tr("Steps")}</h2>
            <div className="controls">
              <output>{tr("{0} of {1}", step - first + 1, last - first + 1)}</output>
              <Button type="button" variant="ghost" size="icon-sm" onClick={() => go(step - 1)} disabled={step <= first} aria-label={tr("Previous step")}><Icon name="prev" /></Button>
              <Button type="button" variant="ghost" size="icon-sm" onClick={toggle} aria-label={playing ? tr("Pause") : tr("Play")}><Icon name={playing ? "pause" : "play"} /></Button>
              <Button type="button" variant="ghost" size="icon-sm" onClick={() => go(step + 1)} disabled={step >= last} aria-label={tr("Next step")}><Icon name="next" /></Button>
            </div>
          </header>
          <ol className="waterfall" ref={list}>
            {spans.map((s, i) => i >= first && (
              <li key={s.id}>
                <button
                  style={{ marginLeft: Math.min((depth.get(s.id) ?? 0) - first, 6) * 12 }}
                  type="button"
                  aria-current={i === step ? "step" : undefined}
                  data-kind={s.kind}
                  data-culprit={s.id === culprit}
                  data-error={s.status === "error"}
                  onClick={(e) => {
                    tapped.current = i === step ? null : e.currentTarget.getBoundingClientRect().top;
                    go(i);
                  }}
                >
                  <span className="mark"><StepIcon span={s} wrong={s.id === culprit || s.status === "error"} /></span>
                  <span className="what">
                    <span title={s.name}>{spanDescriptions.get(s.id)}</span>
                    {s.id === culprit && s.status !== "error" && <small className="bad">{tr("Went wrong here")}</small>}
                    {s.status === "error" && <small className="bad">{tr("Returned an error")}</small>}
                    {s.inherited && <small>{tr("Same as the original run")}</small>}
                  </span>
                  <span className="track">
                    <i style={{ left: `${Math.min((s.startMs / total) * 100, 98)}%`, width: `${Math.max(((s.endMs - s.startMs) / total) * 100, 2)}%` }} />
                  </span>
                  <span className="dur">{ms(s.endMs - s.startMs)}</span>
                </button>
                {inline && i === step && inspector}
              </li>
            ))}
          </ol>
          {demo && <Effects spans={spans.slice(0, step + 1)} tools={trace.setup?.tools ?? []} />}
        </section>
        {!inline && inspector}
      </div>
    </>
  );
}

function Effects({ spans, tools }: { spans: Span[]; tools: Tool[] }) {
  const changing = new Set(tools.filter((t) => t.effect).map((t) => t.name));
  const calls = spans.filter((s) => s.kind === "tool" && s.status === "ok" && changing.has(s.name));
  if (calls.length === 0) return null;
  return (
    <div className="effects">
      <h2>{tr("Changes made up to this step")}</h2>
      <ul>
        {calls.map((s) => (
          <li key={s.id}>
            <code>{s.name}</code>
            <span>{Object.entries(parse<Record<string, unknown>>(s.input) ?? {}).map(([k, v]) => `${k}: ${v !== null && typeof v === "object" ? JSON.stringify(v) : v}`).join(", ")}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Comparison({ fork }: { fork: Trace }) {
  const original = useTrace(fork.forkedFrom!);
  const id = fork.projectId ?? "";
  const bench = useBench(id).data;
  const run = useRun(id, `/traces/${fork.id}`);
  const box = useRef<HTMLDivElement>(null);
  const known = !original.isPending;
  useEffect(() => {
    if (!known || arrived !== fork.id) return;
    arrived = "";
    box.current?.focus({ preventScroll: true });
  }, [known, fork.id]);

  const hasChecks = fork.checks.length > 0;
  const now = hasChecks ? passed(fork) : fork.status !== "error";
  const verdict = !hasChecks
    ? now ? tr("Continued with your prompt.") : tr("The forked run had an error.")
    : !original.data ? now ? tr("This run passes.") : tr("This run fails.")
    : passed(original.data) === now ? now ? tr("Both runs pass.") : tr("The new prompt didn't fix this run.")
    : now ? tr("The new prompt fixes this run.") : tr("The new prompt breaks this run.");
  const text = (fork.promptText ?? "").trim();
  const version = bench?.versions.findLast((v) => v.text === text && current(bench, v).length === bench.project.cases.length);
  const { broke, fixed } = bench && version ? changes(bench, version, bench.versions[bench.versions.indexOf(version) - 1]) : { broke: [], fixed: [] };
  const good = bench && version ? current(bench, version).filter(passed).length : 0;
  const ours = run.sent || run.running?.text.trim() === text;
  const originalPrompt = original.data?.promptText !== undefined
    ? original.data.promptText
    : original.data?.source === "otlp"
      ? receivedPrompt(original.data, original.data.spans.find((s) => s.id === fork.forkSpan))
      : undefined;
  return (
    <div className="compare" data-ok={now} ref={box} tabIndex={-1}>
      <Icon name={now ? "pass" : "fail"} />
      <div role="status">
        <strong>{known || !hasChecks ? verdict : tr("Loading the original run…")}</strong>
        {version && bench ? (
          <p>
            {tr("{0} of {1} tests pass in v{2}", good, bench.project.cases.length, version.n)}
            {broke.length > 0 && <>. <b className="bad">{tr("Broke: {0}", broke.length)}</b></>}
            {fixed.length > 0 && <>. <b className="good">{tr("Fixed: {0}", fixed.length)}</b></>}
          </p>
        ) : <p>{!hasChecks
          ? now ? tr("Compare the steps with the original run, or try another prompt.") : tr("Fork from an earlier step, or change the prompt again.")
          : now ? tr("Run the other tests before you trust it.") : tr("Fork from an earlier step, or change the prompt again.")}</p>}
        {run.error && !run.busy && <p className="error">{run.error.message}</p>}
      </div>
      {version ? <Button asChild><Link to="/projects/$id" params={{ id }}>{tr("See results")}</Link></Button>
        : !hasChecks && fork.forkedFrom ? <Button asChild variant="outline"><Link to="/traces/$id" params={{ id: fork.forkedFrom }}>{tr("Original run")}</Link></Button>
        : now && bench && (
          <Button type="button" aria-disabled={run.busy || undefined} onClick={() => !run.busy && run.start(fork.promptText ?? "")}>
            {run.running && ours ? tr("Running, {0} of {1}", run.running.done, run.running.total) : run.busy ? tr("Running all tests…") : tr("Run all tests with this prompt")}
          </Button>
        )}
      {original.data && (
        <ForkRunDiff original={original.data} fork={fork} />
      )}
      {originalPrompt !== undefined && fork.promptText !== undefined && (
        <details>
          <summary>{tr("What changed in the prompt")}</summary>
          <PromptDiff from={originalPrompt} to={fork.promptText} />
        </details>
      )}
    </div>
  );
}

function traceReply(t: Trace): string {
  for (let i = t.spans.length - 1; i >= 0; i--) {
    const sp = t.spans[i]!;
    if (sp.kind === "llm") {
      const d = parse<Decision>(sp.output);
      if (d?.reply) return d.reply;
      if (sp.output && !sp.output.trim().startsWith("{")) return sp.output.trim();
    }
    if ((sp.kind === "agent" || sp.kind === "other") && sp.output) return sp.output.trim();
  }
  return "";
}

function ForkRunDiff({ original, fork }: { original: Trace; fork: Trace }) {
  const origTools = original.spans.filter((s) => s.kind === "tool").map((s) => `${s.name}(${s.input})`);
  const forkTools = fork.spans.filter((s) => s.kind === "tool").map((s) => `${s.inherited ? "" : "★ "}${s.name}(${s.input})`);
  const origReply = traceReply(original);
  const forkReply = traceReply(fork);
  const sameTools = origTools.join("\n") === fork.spans.filter((s) => s.kind === "tool").map((s) => `${s.name}(${s.input})`).join("\n");
  const sameReply = origReply === forkReply;
  if (sameTools && sameReply) return null;
  return (
    <details open>
      <summary>{tr("What changed in the run")}</summary>
      <div className="mt-2 grid gap-3">
        {!sameTools && (
          <div className="grid gap-2 md:grid-cols-2">
            <div>
              <p className="fine"><strong>{tr("Original tool calls")}</strong></p>
              {origTools.length === 0 ? <p className="fine">{tr("None")}</p> : <pre>{origTools.join("\n")}</pre>}
            </div>
            <div>
              <p className="fine"><strong>{tr("Fork tool calls")}</strong></p>
              {forkTools.length === 0 ? <p className="fine">{tr("None")}</p> : <pre>{forkTools.join("\n")}</pre>}
            </div>
          </div>
        )}
        {!sameReply && (
          <div>
            <p className="fine"><strong>{tr("Final reply")}</strong></p>
            <PromptDiff from={origReply} to={forkReply} />
          </div>
        )}
      </div>
    </details>
  );
}

function Inspector({ trace, span, fork }: { trace: Trace; span: Span; fork: Fork }) {
  const demo = trace.source === "demo";
  const decision = useMemo(() => (demo && span.kind === "llm" ? parse<Decision>(span.output) : null), [demo, span.kind, span.output]);
  const messages = useMemo(() => (demo && span.kind === "llm" ? parse<Message[]>(span.input) : null), [demo, span.kind, span.input]);
  const title = useMemo(() => describe(span, demo), [span, demo]);
  const formattedInput = useMemo(() => (span.input ? pretty(span.input) : ""), [span.input]);
  const formattedOutput = useMemo(() => (span.output ? pretty(span.output) : ""), [span.output]);
  const formattedAttrs = useMemo(() => (!demo && span.attrs && Object.keys(span.attrs).length > 0 ? JSON.stringify(span.attrs, null, 2) : ""), [demo, span.attrs]);

  return (
    <section className="inspector panel" aria-label={tr("Selected step")} tabIndex={0}>
      <h2>{title}</h2>
      {decision ? (
        <>
          {decision.thought && <><h3>{tr("Why")}</h3><p className="thought">{decision.thought}</p></>}
          {decision.call && <h3>{tr("What it asked for")}</h3>}
          {decision.call && <pre>{decision.call.name}({JSON.stringify(decision.call.args, null, 2)})</pre>}
          {decision.reply && <><h3>{tr("Reply")}</h3><blockquote>{decision.reply}</blockquote></>}
          <details>
            <summary>{tr("What the model saw ({0} messages, {1} tokens)", messages?.length ?? 0, count(span.tokensIn))}</summary>
            {messages?.map((m, i) => (
              <div className="msg" key={i}>
                <b>{m.name ?? m.role}</b>
                <pre>{pretty(m.content)}</pre>
              </div>
            ))}
          </details>
          <ForkEditor trace={trace} fork={fork} prompt={messages?.[0]?.content ?? ""} />
        </>
      ) : (
        <>
          {formattedInput && <><h3>{tr("Input")}</h3><pre>{formattedInput}</pre></>}
          {formattedOutput && <><h3>{span.status === "error" ? tr("Error") : tr("Output")}</h3><pre>{formattedOutput}</pre></>}
          {!formattedInput && !formattedOutput && <p className="fine">{tr("This step has no input or output.")}</p>}
          {span.kind === "llm" && <p className="fine">{tr("{0} tokens in, {1} out", count(span.tokensIn), count(span.tokensOut))}</p>}
          {formattedAttrs && (
            <details><summary>{tr("Attributes")}</summary><pre>{formattedAttrs}</pre></details>
          )}
          {!demo && canForkReceived(span) && (
            <ForkEditor trace={trace} fork={fork} prompt={receivedPrompt(trace, span)} />
          )}
        </>
      )}
    </section>
  );
}

function useFork(trace: Trace, spanId?: string) {
  const id = `fork:${trace.id}`;
  const router = useRouter();
  const [text, keep] = useState(() => drafts.get(id));
  const setText = (to: string | null) => {
    if (to === null) drafts.delete(id);
    else drafts.set(id, to);
    keep(to);
  };
  const looking = useRef(spanId);
  useEffect(() => {
    looking.current = spanId;
    return () => {
      looking.current = undefined;
    };
  }, [spanId]);
  const mutation = useForkTrace(trace.id, {
    onSuccess: (t, from) => {
      if (drafts.get(id) === from.prompt) drafts.delete(id);
      const open = () => {
        arrived = t.id;
        return router.navigate({ to: "/traces/$id", params: { id: t.id } });
      };
      if (looking.current === from.spanId) return open();
      const ok = t.checks.length > 0 ? passed(t) : t.status !== "error";
      const msg = t.checks.length > 0
        ? ok ? tr("The run with your prompt passes") : tr("The run with your prompt fails")
        : ok ? tr("The run with your prompt finished") : tr("The run with your prompt had an error");
      (ok ? toast.success : toast.warning)(msg, {
        description: t.name,
        action: { label: tr("Open it"), onClick: () => void open() },
      });
    },
  });
  return { text, setText, busy: mutation.busy, error: mutation.error, start: (prompt: string) => spanId && mutation.mutate({ spanId, prompt }) };
}
type Fork = ReturnType<typeof useFork>;

function ForkEditor({ trace, fork, prompt }: { trace: Trace; fork: Fork; prompt: string }) {
  const { text, setText, busy, error } = fork;
  const config = useConfig();
  const box = useRef<HTMLDivElement>(null);
  const opened = useRef(false);
  useEffect(() => {
    if (opened.current && text !== null) box.current?.querySelector("textarea")?.focus();
    opened.current = false;
  }, [text !== null]);
  if (text === null) {
    return (
      <Button type="button" variant={trace.source === "demo" && !trace.forkedFrom ? "default" : "outline"} className="justify-self-start" onClick={() => {
        opened.current = true;
        setText(prompt);
      }}>{tr("Try another prompt from here")}</Button>
    );
  }
  const changed = text.trim() !== prompt.trim();
  const simulated = trace.source === "demo" && modelOf(trace).endsWith(" (simulated)");
  return (
    <div className="fork" ref={box}>
      {simulated && config && !config.simulated && (
        <p className="fine">
          {tr("This run used the simulated model, so it continues with it. To use {0}, run the tests again.", config.model)}
          {trace.projectId && <> <Link to="/projects/$id" params={{ id: trace.projectId }} className="underline">{tr("Go to the tests")}</Link></>}
        </p>
      )}
      {trace.source !== "demo" && <HowToRun />}
      <PromptEditor
        example={trace.setup?.example}
        simulated={simulated || undefined}
        value={text}
        onChange={setText}
        onRun={() => fork.start(text)}
        canRun={text.trim() !== "" && changed}
        busy={busy}
        error={busy ? undefined : error?.message}
        action={busy ? tr("Running…") : changed ? tr("Continue from this step") : tr("Change the prompt to continue")}
      />
      {!busy && error instanceof ApiError && <Fixes list={adviseError(error.reason, config?.accounts)} />}
      {!busy && <Button type="button" variant="ghost" size="sm" className="justify-self-start" onClick={() => setText(null)}>{changed ? tr("Discard changes") : tr("Cancel")}</Button>}
    </div>
  );
}
