import "@fontsource-variable/archivo/wdth.css";
import "./landing.css";
import { useEffect, useRef } from "react";
import { toast } from "sonner";
import { traceEnv } from "../api";
import { useConfig } from "../data/account";
import { lang, setLang, tr } from "../i18n";
import { Machine, Story } from "./Story";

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
  <a className="l-logo" href={location.pathname === "/welcome" ? "/welcome" : "/"}><img src="/favicon.svg" alt="" width="28" height="28" /> TraceBench</a>
);

/** A title whose words come up one after another. */
function Title({ children }: { children: string }) {
  const first = useRef(children);
  const read = useRef(false);
  // In another language they are just there.
  if (children !== first.current) read.current = true;
  const words = children.split(" ");
  return <h1 data-read={read.current}>{words.map((w, i) => <span key={i}><span style={{ "--i": i } as React.CSSProperties}>{w}</span>{i < words.length - 1 && " "}</span>)}</h1>;
}

export function Landing() {
  useTitle(`TraceBench · ${tr("Find the step where your agent went wrong")}`);
  useFailedSignIn();
  return (
    <div className="landing">
      <a className="l-skip" href="#content">{tr("Skip to content")}</a>
      <header className="l-top">
        <Logo />
        <nav aria-label={tr("Main")}>
          <a href="#versions">{tr("Versions")}</a>
          <a href="#agent">{tr("Your agent")}</a>
        </nav>
        <Languages />
        <Enter className="l-enter" />
      </header>

      <main id="content">
        <Story>
          <Title>{tr("Find the step where your agent went wrong")}</Title>
          <div className="l-lead">
            <p>{tr("Replay a run, change the prompt at that point and see which tests the change fixes or breaks.")}</p>
            <Enter />
          </div>
        </Story>

        <section id="agent" className="l-agent">
          <h2>{tr("Connect the agent you already have.")}</h2>
          <div>
            <p>{tr("If it exports OpenTelemetry, set these variables and its runs arrive here. Any of them can become a test.")}</p>
            <pre tabIndex={0}>{traceEnv()}</pre>
          </div>
          <div>
            <p>{tr("The same tests run in CI, on every pull request. If one fails, so does the check.")}</p>
            <pre tabIndex={0}>{"tracebench test --baseline base.json \\\n  --pr-comment report.md"}</pre>
          </div>
        </section>

        <section className="l-start">
          <Machine />
          <h2>{tr("Release the ball.")}</h2>
          <div>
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
      <header className="l-top"><Logo /><Languages /></header>
      <main>
        <Machine />
        <div className="l-signin-box">
          <Title>{title}</Title>
          <p>{tr("You come back to this page afterwards.")}</p>
          <Enter next={location.pathname + location.search} />
          <p className="l-note">{tr("TraceBench only reads your public profile.")} <a href="/">{tr("Back to the start")}</a></p>
        </div>
      </main>
    </div>
  );
}
