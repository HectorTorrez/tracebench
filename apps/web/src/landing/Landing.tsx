import "./landing.css";
import { useEffect } from "react";
import { toast } from "sonner";
import { traceEnv } from "../api";
import { useConfig } from "../data/account";
import { lang, setLang, tr } from "../i18n";
import { Icon } from "../ui";
import { Demo } from "./Demo";

function useTitle(title: string) {
  useEffect(() => {
    document.title = title;
  }, [title]);
}

function useFailedSignIn() {
  useEffect(() => {
    const url = new URL(location.href);
    if (url.searchParams.get("signin") !== "failed") return;
    toast.error(tr("GitHub didn't complete the sign-in. Try again."), { id: "signin", duration: Infinity });
    // Without it a reload would say it again.
    url.searchParams.delete("signin");
    history.replaceState(history.state, "", url);
  }, []);
}

const GitHub = () => (
  <svg viewBox="0 0 16 16" width="18" height="18" fill="currentColor" aria-hidden="true">
    <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27s1.36.09 2 .27c1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8Z" />
  </svg>
);

/** Signs in, or opens the app for those who don't need to. */
function Enter({ next, className = "l-button" }: { next?: string; className?: string }) {
  const config = useConfig();
  if (config && (!config.accounts || config.user)) return <a className={className} href="/">{tr("Open TraceBench")}</a>;
  return <a className={className} href={`/auth/login${next ? `?next=${encodeURIComponent(next)}` : ""}`}><GitHub /> {tr("Sign in with GitHub")}</a>;
}

const Languages = () => (
  <div className="l-languages" role="group" aria-label={tr("Language")}>
    {(["es", "en"] as const).map((l) => (
      <button key={l} type="button" lang={l} aria-pressed={lang === l} aria-label={l === "es" ? "Español" : "English"} onClick={() => setLang(l)}>{l.toUpperCase()}</button>
    ))}
  </div>
);

const Logo = () => (
  <a className="l-logo" href={location.pathname === "/welcome" ? "/welcome" : "/"}><img src="/favicon.svg" alt="" width="26" height="26" /> TraceBench</a>
);

/** The versions of the example, as its results page shows them. */
const VERSIONS = [
  ["Simple refund", true, false, true],
  ["Outside the refund window", false, true, true],
  ["Expensive order", false, true, true],
  ["Someone else's order", false, true, true],
  ["Just asking for status", true, true, true],
] as const;

function Versions() {
  return (
    <div className="l-shot">
      <table className="matrix">
        <thead>
          <tr><th scope="col">{tr("Test")}</th><th scope="col">v1</th><th scope="col">v2</th><th scope="col">v3<small>{tr("latest")}</small></th></tr>
        </thead>
        <tbody>
          {VERSIONS.map(([title, ...results]) => (
            <tr key={title}>
              <th scope="row">{tr(title)}</th>
              {results.map((ok, i) => {
                const changed = i > 0 && results[i - 1] !== ok;
                return (
                  <td key={i}><span className="cell" data-ok={ok} data-diff={changed ? (ok ? "fixed" : "broke") : undefined}>
                    <Icon name={ok ? "pass" : "fail"} />{changed ? (ok ? tr("Fixed") : tr("Broke")) : ok ? tr("Pass") : tr("Fail")}
                  </span></td>
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
      <div className="diff">
        <div data-kind="del"><span>−</span><p>{tr("Escalate to a human refunds over")} <mark>$40</mark></p></div>
        <div data-kind="add"><span>+</span><p>{tr("Escalate to a human refunds over")} <mark>$200</mark></p></div>
      </div>
    </div>
  );
}

function FromFailure() {
  return (
    <div className="l-shot l-case">
      <blockquote>{tr("Hi! The apron from order #1042 doesn't fit. Can I get a refund?")}</blockquote>
      <h3>{tr("What should have happened")}</h3>
      <ul className="checks">
        {[tr("Calls {0} once, with $64", "issue_refund"), tr("Never calls {0}", "escalate_to_human"), tr("Replies to the customer")].map((check) => (
          <li key={check}><Icon name="pass" /><div>{check}</div></li>
        ))}
      </ul>
      <p className="l-saved"><Icon name="plus" /> {tr("Added to Refund store")}</p>
    </div>
  );
}

/** What the command line prints and what it leaves on the pull request when the limit goes back
 * to $40 in examples/refund-store. */
function Ci() {
  return (
    <div className="l-ci-shots">
      <pre tabIndex={0}>
        <b>$ tracebench test --pr-comment report.md</b>{"\n"}
        <span data-tone="bad">FAIL</span>{"  Simple refund\n"}
        <span data-tone="dim">{"      Never calls escalate_to_human:\n      called with order_id 1042,\n      reason over approval limit\n"}</span>
        {["Outside the refund window", "Expensive order", "Someone else's order", "Already refunded"].map((t) => <span key={t}><span data-tone="ok">PASS</span>{`  ${t}\n`}</span>)}
        <span data-tone="dim">{"…\n"}</span>
        {"\n7 of 8 passed, 1 regressed"}
      </pre>
      <div className="l-pr">
        <p className="l-pr-head"><Icon name="fail" /> <b>TraceBench Eval Report — Failed</b></p>
        <dl>
          <div><dt>Project</dt><dd>Refund store</dd></div>
          <div><dt>Passed</dt><dd>7/8</dd></div>
          <div><dt>Regressed</dt><dd>1</dd></div>
          <div><dt>Avg Time</dt><dd>3.40 s</dd></div>
          <div><dt>Cost</dt><dd>$0.0411</dd></div>
        </dl>
        <p><b>Failing tests</b><br />Refund store / Simple refund</p>
      </div>
    </div>
  );
}

export function Landing() {
  const title = tr("Change the prompt and see what you fix and what you break");
  useTitle(`TraceBench · ${title}`);
  useFailedSignIn();
  return (
    <div className="landing">
      <a className="l-skip" href="#content">{tr("Skip to content")}</a>
      <header className="l-top">
        <div className="l-wide">
          <Logo />
          <nav aria-label={tr("Main")}>
            <a href="#versions">{tr("Versions")}</a>
            <a href="#failure">{tr("From failure to test")}</a>
            <a href="#ci">CI</a>
            <a href="#agent">{tr("Your agent")}</a>
          </nav>
          <Languages />
          <Enter className="l-button l-small" />
        </div>
      </header>

      <main id="content">
        <div className="l-hero">
          <div className="l-wide">
            <h1>{title}</h1>
            <p>{tr("The test bench for AI agents. Open the run that failed, fix the prompt at that step and run all your tests again.")}</p>
            <div className="l-actions">
              <Enter />
              <a className="l-button l-plain" href="#agent">{tr("Connect your agent")}</a>
            </div>
          </div>
          <div className="l-stage"><div className="l-wide"><Demo /></div></div>
        </div>

        <section id="versions" className="l-wide l-section l-versions">
          <div className="l-text">
            <h2>{tr("Every prompt is a version you can compare")}</h2>
            <p>{tr("Version 2 fixed three tests and broke one that worked. You see it before your customers do, next to the line that caused it.")}</p>
          </div>
          <Versions />
        </section>

        <section id="failure" className="l-wide l-section l-split">
          <FromFailure />
          <div className="l-text">
            <h2>{tr("A real failure becomes a test")}</h2>
            <p>{tr("Open the run that went wrong and choose “Create test”. The message, the prompt and the calls are already filled in. You say what should have happened.")}</p>
          </div>
        </section>

        <section id="ci" className="l-dark">
          <div className="l-wide l-section">
            <div className="l-text">
              <h2>{tr("If a change breaks something, the pull request says so")}</h2>
              <p>{tr("The tests live in your repository and run with a single binary. If one fails, so does the check.")}</p>
            </div>
            <Ci />
          </div>
        </section>

        <section id="agent" className="l-wide l-section l-split">
          <div className="l-text">
            <h2>{tr("Connect the agent you already have")}</h2>
            <p>{tr("If it exports OpenTelemetry, set these variables and its runs arrive here.")}</p>
          </div>
          <div className="l-connect">
            <pre tabIndex={0}>{traceEnv()}</pre>
            <ul aria-label={tr("Formats it reads")}>
              {["OpenTelemetry", "OpenInference", "OpenLLMetry", "Vercel AI SDK"].map((f) => <li key={f}><Icon name="pass" />{f}</li>)}
            </ul>
          </div>
        </section>

        <section className="l-end">
          <div className="l-wide">
            <h2>{tr("Start with the refund store")}</h2>
            <p>{tr("The example is ready and its simulated model is free. To run your own projects with Claude, add your API key: it is stored encrypted.")}</p>
            <Enter />
            <p className="l-note">{tr("TraceBench only reads your public profile.")}</p>
          </div>
        </section>
      </main>
    </div>
  );
}

/** For whoever opens a page of the app without a session. They come back to it afterwards. */
export function SignIn() {
  const joining = location.pathname.startsWith("/join/");
  const title = joining ? tr("Sign in to join the team") : tr("Sign in to continue");
  useTitle(`${title} · TraceBench`);
  useFailedSignIn();
  return (
    <div className="landing l-signin">
      <header className="l-top"><div className="l-wide"><Logo /><Languages /></div></header>
      <main>
        <div className="l-card">
          <h1>{title}</h1>
          <p>{tr("You come back to this page afterwards.")}</p>
          <Enter next={location.pathname + location.search} />
          <p className="l-note">{tr("TraceBench only reads your public profile.")} <a href="/">{tr("Back to the start")}</a></p>
        </div>
      </main>
    </div>
  );
}
