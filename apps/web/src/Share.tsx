import { Link, useParams, useSearch } from "@tanstack/react-router";
import { useEffect } from "react";
import { usePublicShare } from "./data/shares";
import { ago, cost, count, modelOf, ms, passed, type PublicShare, type RunMeta, type Trace } from "./api";
import { Failed } from "./Failed";
import { fromServer, tr } from "./i18n";
import { Loading } from "./Loading";
import { describe, firstStep, pretty, StepIcon } from "./step";
import { Icon, Status } from "./ui";

function safeHttpUrl(raw?: string): string | undefined {
  if (!raw) return undefined;
  try {
    const u = new URL(raw);
    return u.protocol === "http:" || u.protocol === "https:" ? u.toString() : undefined;
  } catch {
    return undefined;
  }
}

export function Meta({ meta }: { meta?: RunMeta }) {
  if (!meta) return null;
  const ciUrl = safeHttpUrl(meta.ciUrl);
  return (
    <>
      {meta.pr && <span>PR #{meta.pr}</span>}
      {meta.branch && <code>{meta.branch}</code>}
      {meta.commit && <code>{meta.commit.slice(0, 8)}</code>}
      {ciUrl && <a href={ciUrl} target="_blank" rel="noreferrer">{tr("CI run")}</a>}
    </>
  );
}

export function SharePage() {
  const { token } = useParams({ from: "/share/$token" });
  const { run } = useSearch({ from: "/share/$token" });
  const share = usePublicShare(token, run);
  const heading = share.data?.kind === "trace" ? share.data.trace.name : share.data && `${share.data.projectName} v${share.data.version.n}`;
  useEffect(() => {
    if (heading) document.title = `${heading} · TraceBench`;
  }, [heading]);
  return (
    <main className="alone share-page">
      <header className="share-head">
        <Link to="/" className="brand"><img src="/favicon.svg" alt="" width="24" height="24" /> TraceBench</Link>
      </header>
      {share.error && !share.data && (
        <Failed title={tr("This shared link isn't available")} error={share.error} retry={() => void share.refetch()} />
      )}
      {share.isPending && <Loading label={tr("Loading shared report…")} />}
      {run && share.data && <p className="crumb"><Link to="/share/$token" params={{ token }}>{tr("Back to the report")}</Link></p>}
      {share.data && (share.data.kind === "trace"
        ? <SharedTrace share={share.data} />
        : <SharedVersion share={share.data} />)}
    </main>
  );
}

function SharedTrace({ share }: { share: Extract<PublicShare, { kind: "trace" }> }) {
  const { trace } = share;
  return (
    <div className="share-body">
      <div className="page-head">
        <div>
          <h1>{trace.name || tr("Unnamed run")}</h1>
          <p className="facts">
            {trace.checks.length > 0 ? <Status ok={passed(trace)} /> : trace.status === "error" && <Status ok={false}>{tr("Had an error")}</Status>}
            <span>{fromServer(modelOf(trace))}</span>
            <span>{ms(trace.durationMs)}</span>
            {trace.tokensIn + trace.tokensOut > 0 && <span>{count(trace.tokensIn + trace.tokensOut)} {tr("tokens")}</span>}
            {cost([trace]) && <span>{cost([trace])}</span>}
            {share.createdBy && <span>{tr("Shared by {0}", share.createdBy)}</span>}
            <span>{ago(share.createdAt)}</span>
          </p>
        </div>
      </div>

      {trace.checks.length > 0 && (
        <section className="panel share-panel">
          <h2>{tr("Checks")}</h2>
          <ul className="checks">
            {trace.checks.map((c, i) => (
              <li key={i} data-ok={c.pass}>
                <Icon name={c.pass ? "pass" : "fail"} />
                <div>{fromServer(c.label)}{(!c.pass || c.kind === "judge" || c.label.startsWith("Judge:")) && c.got && <p>{fromServer(c.got)}</p>}</div>
              </li>
            ))}
          </ul>
        </section>
      )}

      {trace.promptText && (
        <details className="panel share-panel">
          <summary>{tr("Prompt")}</summary>
          <pre className="mt-2">{trace.promptText}</pre>
        </details>
      )}

      <section className="panel share-panel">
        <h2>{tr("Steps")}</h2>
        <div className="share-steps">
          {trace.spans.slice(firstStep(trace)).map((sp) => {
            const wrong = sp.status === "error" || trace.checks.some((c) => !c.pass && c.spanId === sp.id);
            return (
              <details key={sp.id} open={wrong} data-kind={sp.kind} data-error={wrong}>
                <summary>
                  <span className="mark"><StepIcon span={sp} wrong={wrong} /></span>
                  <span className="what">{describe(sp, trace.source === "demo")}</span>
                  <span className="dur">{ms(sp.endMs - sp.startMs)}</span>
                </summary>
                {sp.input && <><h3>{tr("Input")}</h3><pre>{pretty(sp.input)}</pre></>}
                {sp.output && <><h3>{sp.status === "error" ? tr("Error") : tr("Output")}</h3><pre>{pretty(sp.output)}</pre></>}
              </details>
            );
          })}
        </div>
      </section>
    </div>
  );
}

function SharedVersion({ share }: { share: Extract<PublicShare, { kind: "version" }> }) {
  const { version, cases, token } = share;
  const ran = cases.flatMap((c) => version.results[c.id] ?? []);
  const passCount = ran.filter(passed).length;
  const models = [...new Set(ran.map(modelOf))].map((m) => m.replace(" (simulated)", "")).join(", ");
  const totalCost = cost(ran);

  return (
    <div className="share-body">
      <div className="page-head">
        <div>
          <h1>{share.projectName} <span className="muted">v{version.n}</span></h1>
          <p className="facts">
            <Status ok={passCount === cases.length && cases.length > 0}>{tr("{0} of {1} pass", passCount, cases.length)}</Status>
            {models && <span>{models}</span>}
            {totalCost && <span>{totalCost}</span>}
            <span>{ago(version.createdAt)}</span>
            <Meta meta={version.meta} />
          </p>
        </div>
      </div>

      <section className="panel results" aria-label={tr("Results")}>
        <table className="matrix">
          <thead><tr><th scope="col">{tr("Test")}</th><th scope="col">{tr("Result")}</th></tr></thead>
          <tbody>
            {cases.map((c) => {
              const t: Trace | undefined = version.results[c.id] as Trace | undefined;
              const s = version.stats?.[c.id];
              const ok = t ? passed(t) : false;
              const why = t?.checks.find((k) => !k.pass);
              return (
                <tr key={c.id}>
                  <th scope="row">
                    {c.title}
                    {why && <small>{fromServer(why.label)}: {fromServer(why.got)}</small>}
                  </th>
                  <td>
                    {!t ? <span className="cell none">{tr("Not run")}</span> : (
                      <Link to="/share/$token" params={{ token }} search={{ run: t.id }} className="cell row-link" data-ok={ok}>
                        <Icon name={ok ? "pass" : "fail"} />
                        {s && s.total > 1 ? `${s.passed}/${s.total}` : ok ? tr("Pass") : tr("Fail")}
                      </Link>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </section>

      {version.text && (
        <details className="panel share-panel">
          <summary>{tr("Prompt")}</summary>
          <pre className="mt-2">{version.text}</pre>
        </details>
      )}
    </div>
  );
}
