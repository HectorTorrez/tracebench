import { useQuery } from "@tanstack/react-query";
import { Link, useParams, useSearch } from "@tanstack/react-router";
import { useEffect } from "react";
import { Badge } from "@/components/ui/badge";
import { ago, api, cost, count, modelOf, ms, passed, type PublicShare, type RunMeta, type Span, type Trace } from "./api";
import { Failed } from "./Failed";
import { fromServer, tr } from "./i18n";
import { Loading } from "./Loading";
import { Icon, Status } from "./ui";

function pretty(text: string) {
  try {
    const v = JSON.parse(text);
    return v !== null && typeof v === "object" ? JSON.stringify(v, null, 2) : text;
  } catch {
    return text;
  }
}

export function MetaBadges({ meta }: { meta?: RunMeta }) {
  if (!meta) return null;
  const items = [
    meta.pr ? `PR #${meta.pr}` : "",
    meta.branch || "",
    meta.commit ? meta.commit.slice(0, 8) : "",
  ].filter(Boolean);
  if (items.length === 0 && !meta.ciUrl) return null;
  return (
    <span className="ci-badges">
      {items.map((label) => <Badge key={label} variant="outline" className="font-mono text-[11px]">{label}</Badge>)}
      {meta.ciUrl && (
        <a href={meta.ciUrl} target="_blank" rel="noreferrer" className="textlink text-[12px]">{tr("CI run")}</a>
      )}
    </span>
  );
}

export function SharePage() {
  const { token } = useParams({ from: "/share/$token" });
  const { run } = useSearch({ from: "/share/$token" });
  const share = useQuery({ queryKey: ["share", token, run], queryFn: () => api.publicShare(token, run), staleTime: 60_000 });
  const heading = share.data?.kind === "trace" ? share.data.trace.name : share.data && `${share.data.projectName} · v${share.data.version.n}`;
  useEffect(() => {
    if (heading) document.title = `${heading} · TraceBench`;
  }, [heading]);
  return (
    <main className="alone share-page">
      <header className="share-head">
        <Link to="/" className="brand"><img src="/favicon.svg" alt="" width="24" height="24" /> TraceBench</Link>
        <Badge variant="outline">{tr("Shared read-only")}</Badge>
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
                <span><strong>{fromServer(c.label)}</strong>: {fromServer(c.got)}</span>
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
        <h2>{tr("Steps")} ({trace.spans.length})</h2>
        <div className="share-steps">
          {trace.spans.map((sp: Span) => (
            <details key={sp.id} className="share-step" open={sp.status === "error" || sp.kind === "tool"}>
              <summary>
                <Badge variant={sp.status === "error" ? "failure" : "outline"}>{sp.kind}</Badge>
                <code>{sp.name}</code>
                <span className="fine ml-auto">{ms(sp.endMs - sp.startMs)}</span>
              </summary>
              <div className="share-step-io">
                {sp.input && (
                  <div>
                    <p className="fine">{tr("Input")}</p>
                    <pre>{pretty(sp.input)}</pre>
                  </div>
                )}
                {sp.output && (
                  <div>
                    <p className="fine">{tr("Output")}</p>
                    <pre>{pretty(sp.output)}</pre>
                  </div>
                )}
              </div>
            </details>
          ))}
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
  const avgMs = ran.length > 0 ? ran.reduce((n, t) => n + t.durationMs, 0) / ran.length : 0;

  return (
    <div className="share-body">
      <div className="page-head">
        <div>
          <h1>{share.projectName} · v{version.n}</h1>
          <p className="facts">
            <Status ok={passCount === cases.length && cases.length > 0}>{tr("{0} of {1} pass", passCount, cases.length)}</Status>
            {models && <span>{models}</span>}
            {ran.length > 0 && <span>{ms(avgMs)}</span>}
            {totalCost && <span>{totalCost}</span>}
            <span>{ago(version.createdAt)}</span>
          </p>
          <div className="mt-2"><MetaBadges meta={version.meta} /></div>
        </div>
      </div>

      <section className="panel share-panel">
        <h2>{tr("Results")}</h2>
        <div className="scroll">
          <table className="matrix">
            <thead>
              <tr>
                <th scope="col">{tr("Test")}</th>
                <th scope="col">{tr("Result")}</th>
                <th scope="col">{tr("Time")}</th>
                <th scope="col">{tr("Details")}</th>
              </tr>
            </thead>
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
                      {c.expect && <small>{c.expect}</small>}
                    </th>
                    <td>
                      {!t ? <span className="cell none">{tr("Not run")}</span> : (
                        <Link to="/share/$token" params={{ token }} search={{ run: t.id }} className="cell" data-ok={ok}>
                          <Icon name={ok ? "pass" : "fail"} />
                          {s && s.total > 1 ? `${s.passed}/${s.total}` : ok ? tr("Pass") : tr("Fail")}
                        </Link>
                      )}
                    </td>
                    <td>{t ? ms(t.durationMs) : "–"}</td>
                    <td className="fine">{why ? `${fromServer(why.label)}: ${fromServer(why.got)}` : t ? tr("All checks pass") : "–"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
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
