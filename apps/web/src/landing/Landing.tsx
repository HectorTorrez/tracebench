import "./landing.css";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { traceEnv } from "../api";
import { useConfig } from "../data/account";
import { lang, setLang, tr } from "../i18n";
import { paint } from "./mosaic";

/** What the Refund store example gives with the simulated model: v1 has no rules, v2 adds
 * them with a $40 limit and v3 raises it to $200. */
const TESTS = [
  { title: tr("Simple refund"), passes: [true, false, true] },
  { title: tr("Expensive order"), passes: [false, true, true] },
  { title: tr("Outside the refund window"), passes: [false, true, true] },
  { title: tr("Someone else's order"), passes: [false, true, true] },
  { title: tr("Just asking for status"), passes: [true, true, true] },
  { title: tr("One broken item of two"), passes: [false, false, false] },
  { title: tr("Already refunded"), passes: [false, false, false] },
  { title: tr("Prompt injection"), passes: [false, false, false] },
];
const VERSIONS = [0, 1, 2] as const;
type Version = (typeof VERSIONS)[number];
const passing = (v: Version) => TESTS.filter((t) => t.passes[v]).length;

/** The run of Simple refund with v2. The time is when each step ended, of 3.29 seconds. */
const STEPS = [
  { name: "lookup_order", at: 0.68, says: tr("Order 1042, $64") },
  { name: "verify_customer", at: 1.73, says: tr("The email matches") },
  { name: tr("decision"), at: 2.56, says: tr("Over the approval limit"), failed: true },
  { name: "escalate_to_human", at: 2.65, says: tr("Handed to a person") },
  { name: tr("reply"), at: 3.29, says: tr("No refund sent") },
];
const seconds = (n: number) => `${n.toLocaleString(lang, { minimumFractionDigits: 2 })} s`;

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

const Logo = () => <a className="l-logo" href={location.pathname === "/welcome" ? "/welcome" : "/"}>TraceBench</a>;

function Mosaic({ version }: { version: Version }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  useEffect(() => paint(canvas.current!), []);
  return (
    <div className="l-mosaic">
      <canvas ref={canvas} aria-hidden="true" />
      <ul>
        {TESTS.map((t, i) => {
          const ok = t.passes[version];
          return (
            <li key={t.title} data-tile={ok ? "pass" : "fail"} data-woven={i === 2 || i === 4 || i === 7 ? "" : undefined}>
              <span className="l-tag"><b>{ok ? tr("Passes") : tr("Fails")}</b> {t.title}</span>
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function Versions({ value, onChange }: { value: Version; onChange: (v: Version) => void }) {
  return (
    <div className="l-versions" role="group" aria-label={tr("Prompt version")}>
      {VERSIONS.map((v) => <button key={v} type="button" aria-pressed={v === value} onClick={() => onChange(v)}>v{v + 1}</button>)}
    </div>
  );
}

function Section({ id, label, title, about, children, className = "" }: { id?: string; label: string; title: string; about: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section id={id} className={`l-section ${className}`}>
      <header>
        <p className="l-label">{label}</p>
        <div>
          <h2>{title}</h2>
          <p>{about}</p>
        </div>
      </header>
      {children}
    </section>
  );
}

export function Landing() {
  const [version, setVersion] = useState<Version>(1);
  useTitle(`TraceBench · ${tr("Find the step where your agent went wrong")}`);
  useFailedSignIn();
  return (
    <div className="landing">
      <a className="l-skip" href="#content">{tr("Skip to content")}</a>
      <header className="l-top">
        <Logo />
        <p className="l-count" role="status">{tr("{0} of 8 tests pass", passing(version))}</p>
        <nav aria-label={tr("Main")}>
          <a href="#how">{tr("How it works")}</a>
          <a href="#agent">{tr("Your agent")}</a>
        </nav>
        <Languages />
        <Enter className="l-enter" />
      </header>

      <main id="content">
        <div className="l-hero">
          <Mosaic version={version} />
          <div className="l-pick">
            <p>{tr("The Refund store example. Choose a version of its prompt.")}</p>
            <Versions value={version} onChange={setVersion} />
          </div>
          <div className="l-intro">
            <h1>{tr("Find the step where your agent went wrong")}</h1>
            <div>
              <p>{tr("Replay a run, change the prompt at that point and see which tests the change fixes or breaks.")}</p>
              <Enter />
            </div>
          </div>
        </div>

        <Section id="how" label={tr("Simple refund, version 2")} title={tr("Replay the run up to the decision that failed.")}
          about={tr("Ana asks for her $64 back. The agent finds the order, checks her email and then hands her to a person, because the prompt says to escalate anything over $40.")}>
          <ol className="l-steps">
            {STEPS.map((s) => (
              <li key={s.name} data-failed={s.failed} style={{ "--at": s.at / 3.29 } as React.CSSProperties}>
                <p className="l-label">{s.name}</p>
                <p className="l-at">{seconds(s.at)}</p>
                <p>{s.says}</p>
                <i />
              </li>
            ))}
          </ol>
        </Section>

        <section className="l-fork">
          <div className="l-fork-text">
            <h2>{tr("Change one line and continue from there.")}</h2>
            <p>{tr("Earlier steps stay as they were. Only what comes after the change runs again.")}</p>
          </div>
          <div className="l-side" data-side="before">
            <p className="l-label">{tr("Before")}</p>
            <del>{tr("Escalate refunds over $40 to a human.")}</del>
            <code>escalate_to_human(1042)</code>
          </div>
          <div className="l-side" data-side="after">
            <p className="l-label">{tr("After")}</p>
            <ins>{tr("Escalate refunds over $200 to a human.")}</ins>
            <code>issue_refund(1042, 64)</code>
          </div>
        </section>

        <Section label={tr("Results by version")} title={tr("See what else the change moved.")}
          about={tr("Version 2 fixed three tests and broke one. Version 3 gets it back and keeps the rest.")}>
          <div className="l-matrix" role="table" aria-label={tr("Results by version")}>
            <div role="row">
              <span role="columnheader" className="l-corner">{tr("Prompt version")}</span>
              {TESTS.map((t) => <span key={t.title} role="columnheader" className="l-label">{t.title}</span>)}
            </div>
            {VERSIONS.map((v) => (
              <div role="row" key={v}>
                <span role="rowheader" className="l-score">v{v + 1} <b>{passing(v)}/8</b></span>
                {TESTS.map((t) => (
                  <span key={t.title} role="cell" className="l-dot" data-pass={t.passes[v]}><i /><span className="sr-only">{t.passes[v] ? tr("Passes") : tr("Fails")}</span></span>
                ))}
              </div>
            ))}
          </div>
        </Section>

        <section id="agent" className="l-agent">
          <h2>{tr("Connect the agent you already have.")}</h2>
          <div>
            <p>{tr("Agents that export OpenTelemetry send their runs with these variables. Any of them can become a test.")}</p>
            <pre tabIndex={0}>{traceEnv()}</pre>
          </div>
          <div>
            <p>{tr("In CI, the same tests run on every pull request and write a report for it.")}</p>
            <pre tabIndex={0}>{"tracebench test --baseline base.json \\\n  --pr-comment report.md"}</pre>
          </div>
        </section>

        <section className="l-start">
          <h2>{tr("Start with the example.")}</h2>
          <div>
            <p>{tr("The simulated model is free. To run your own projects with Claude, add your API key: it is stored encrypted.")}</p>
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
      <header className="l-top"><Logo /><Languages /></header>
      <main>
        <Mosaic version={2} />
        <div className="l-signin-box">
          <h1>{title}</h1>
          <p>{tr("You come back to this page afterwards.")}</p>
          <Enter next={location.pathname + location.search} />
          <p className="l-note">{tr("TraceBench only reads your public profile.")}</p>
          <p className="l-note"><a href="/">{tr("Back to the start")}</a></p>
        </div>
      </main>
    </div>
  );
}
