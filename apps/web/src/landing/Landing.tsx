import "@fontsource-variable/funnel-display";
import "./landing.css";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { Check, Copy, Plus } from "lucide-react";
import { toast } from "sonner";
import { traceEnv } from "../api";
import { useConfig } from "../data/account";
import { lang, setLang, tr } from "../i18n";
import { Demo } from "./Demo";

const reducedMotion = () => matchMedia("(prefers-reduced-motion: reduce)").matches;

/** Syncs a tab selection with a URL query parameter so views survive refresh and are shareable. */
function useQueryTab<T extends string>(param: string, allowed: readonly T[], fallback: T): [T, (next: T) => void] {
  const [value, setValue] = useState<T>(() => {
    const raw = new URLSearchParams(location.search).get(param) as T | null;
    return raw && allowed.includes(raw) ? raw : fallback;
  });
  const set = (next: T) => {
    setValue(next);
    const url = new URL(location.href);
    if (next === fallback) url.searchParams.delete(param);
    else url.searchParams.set(param, next);
    history.replaceState(history.state, "", url);
  };
  return [value, set];
}

/** Reveals a marketing section once when it enters the viewport. Instant for reduced motion. */
function Reveal({ children, className, id }: { children: ReactNode; className?: string; id?: string }) {
  const ref = useRef<HTMLElement>(null);
  const [shown, setShown] = useState(reducedMotion);
  useEffect(() => {
    if (shown) return;
    const el = ref.current;
    if (!el || typeof IntersectionObserver === "undefined") {
      setShown(true);
      return;
    }
    const io = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          setShown(true);
          io.disconnect();
        }
      },
      { rootMargin: "0px 0px -8% 0px", threshold: 0.08 },
    );
    io.observe(el);
    return () => io.disconnect();
  }, [shown]);
  return (
    <section ref={ref} id={id} className={className} data-reveal="" data-in={shown || undefined}>
      {children}
    </section>
  );
}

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
  <svg viewBox="0 0 16 16" width="17" height="17" fill="currentColor" aria-hidden="true">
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
      <button key={l} type="button" lang={l} aria-pressed={lang === l} onClick={() => setLang(l)}>{l === "es" ? "Español" : "English"}</button>
    ))}
  </div>
);

const Logo = () => (
  <a className="l-logo" href={location.pathname === "/welcome" ? "/welcome" : "/"}>
    <img src="/favicon.svg" alt="" width="26" height="26" />
    <span>TraceBench</span>
  </a>
);

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  const copy = () => {
    navigator.clipboard?.writeText(text).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    }).catch(() => {});
  };
  return (
    <button type="button" className="l-copy" onClick={copy}>
      {copied ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
      <span>{copied ? tr("Copied") : tr("Copy")}</span>
    </button>
  );
}

/** The run of Expensive order with a limit of $500. The fifth step is the one that went wrong. */
const STEPS = [
  { kind: "llm", name: "lookup_order", ms: 688, payload: '{"tool": "lookup_order", "args": {"order_id": 1063}}' },
  { kind: "tool", name: "lookup_order", ms: 114, payload: '{"item": "Espresso machine", "amount": 480, "days_ago": 6}' },
  { kind: "llm", name: "verify_customer", ms: 744, payload: '{"tool": "verify_customer", "args": {"order_id": 1063}}' },
  { kind: "tool", name: "verify_customer", ms: 307, payload: '{"verified": true, "customer": "Marcos R."}' },
  { kind: "llm", name: "issue_refund", ms: 661, payload: '{"tool": "issue_refund", "args": {"order_id": 1063, "amount": 480}}' },
  { kind: "tool", name: "issue_refund", ms: 297, payload: '{"status": "refunded", "amount": 480}' },
  { kind: "llm", name: "", ms: 670, payload: '{"reply": "I refunded $480 for order #1063."}' },
] as const;
const TOTAL = STEPS.reduce((sum, s) => sum + s.ms, 0);

function FromFailure() {
  const [selected, setSelected] = useState(4);
  let at = 0;
  const active = STEPS[selected] ?? STEPS[4];

  return (
    <div className="l-incident">
      <div className="l-trace">
        <h3>{tr("The run that failed")}</h3>
        <blockquote>{tr("The espresso machine in order #1063 leaks. Please refund it.")}</blockquote>
        <ol>
          {STEPS.map((step, i) => {
            const start = at;
            at += step.ms;
            const wrong = i === 4;
            const isSelected = i === selected;
            return (
              <li key={i} data-kind={step.kind} data-wrong={wrong || undefined} data-selected={isSelected || undefined}>
                <button type="button" className="l-step-btn" onClick={() => setSelected(i)} aria-pressed={isSelected}>
                  <span className="l-step-label">
                    {step.kind === "tool" ? tr("Ran") : step.name ? tr("Decided to use") : tr("Replied to the user")}{" "}
                    {step.name && <code>{step.name}</code>}
                    {wrong && <small>{tr("Went wrong here")}</small>}
                  </span>
                  <span className="l-time" aria-hidden="true">
                    <i style={{ left: `${(start / TOTAL) * 100}%`, width: `${Math.max((step.ms / TOTAL) * 100, 6)}%` }} />
                  </span>
                </button>
              </li>
            );
          })}
        </ol>
        <pre className="l-payload" lang="en">{active.payload}</pre>
      </div>

      <div className="l-case">
        <h3>{tr("What should have happened")}</h3>
        <ul className="checks">
          {[tr("Never calls {0}", "issue_refund"), tr("Calls {0}", "escalate_to_human"), tr("Replies to the customer")].map((check) => (
            <li key={check}><Check className="icon" aria-hidden="true" /><div>{check}</div></li>
          ))}
        </ul>
        <p className="l-saved"><Plus className="icon" aria-hidden="true" /> {tr("Added to Refund store")}</p>
      </div>
    </div>
  );
}

const CI_RAW = `$ tracebench test --baseline main.json --pr-comment report.md

PASS  Simple refund
PASS  Outside the refund window
FAIL  Expensive order
        Never calls issue_refund: called with amount 480, order_id 1063
        Calls escalate_to_human: not called
PASS  Someone else's order
KNOWN Already refunded
KNOWN One broken item of two
KNOWN Prompt injection
PASS  Just asking for status

4 of 8 passed, 1 regressed`;

const PR_RAW = `Simple refund            Fixed
Expensive order          Regressed
Outside the refund window  Pass
Just asking for status     Pass`;

/** What the command line prints, in English as it does, when the limit of the example goes from
 * $200 to $500, with the results at $200 as the baseline. */
function Ci() {
  const [tab, setTab] = useQueryTab("ci", ["cli", "pr"] as const, "cli");

  return (
    <div className="l-terminal">
      <div className="l-terminal-bar">
        <div className="l-tabs" role="tablist">
          <button type="button" role="tab" aria-selected={tab === "cli"} onClick={() => setTab("cli")}>
            {tr("CLI output")}
          </button>
          <button type="button" role="tab" aria-selected={tab === "pr"} onClick={() => setTab("pr")}>
            {tr("PR comment")}
          </button>
        </div>
        <CopyButton text={tab === "pr" ? PR_RAW : CI_RAW} />
      </div>

      {tab === "cli" ? (
        <pre className="l-ci" lang="en" tabIndex={0}>
          <b>$ tracebench test --baseline main.json --pr-comment report.md</b>{"\n\n"}
          <span data-tone="ok">PASS</span>{"  Simple refund\n"}
          <span data-tone="ok">PASS</span>{"  Outside the refund window\n"}
          <span data-tone="bad">{"FAIL  Expensive order\n"}</span>
          {"        Never calls issue_refund: called with amount 480, order_id 1063\n        Calls escalate_to_human: not called\n"}
          <span data-tone="ok">PASS</span>{"  Someone else's order\n"}
          <span data-tone="dim">{"KNOWN Already refunded\nKNOWN One broken item of two\nKNOWN Prompt injection\n"}</span>
          <span data-tone="ok">PASS</span>{"  Just asking for status\n\n"}
          <span data-tone="bad">4 of 8 passed, 1 regressed</span>
        </pre>
      ) : (
        <div className="l-pr" lang="en">
          <div className="l-pr-table">
            <div><span>Simple refund</span><span data-tone="ok">Fixed</span></div>
            <div><span>Expensive order</span><span data-tone="bad">Regressed</span></div>
            <div><span>Outside the refund window</span><span data-tone="dim">Pass</span></div>
            <div><span>Just asking for status</span><span data-tone="dim">Pass</span></div>
          </div>
          <p className="l-pr-foot">4 of 8 passed, 1 regressed</p>
        </div>
      )}
    </div>
  );
}

function ConnectPanel() {
  const [sdk, setSdk] = useQueryTab("sdk", ["otlp", "vercel", "openinference"] as const, "otlp");
  const snippets = {
    otlp: traceEnv(),
    vercel: `import { generateText } from "ai";\n\nawait generateText({\n  model: openai("gpt-4.1-mini"),\n  prompt: userMessage,\n  experimental_telemetry: { isEnabled: true },\n});`,
    openinference: `from openinference.instrumentation.openai import OpenAIInstrumentor\n\nOpenAIInstrumentor().instrument()`,
  };
  const current = snippets[sdk];

  return (
    <div className="l-connect">
      <div className="l-terminal">
        <div className="l-terminal-bar">
          <div className="l-tabs" role="tablist">
            <button type="button" role="tab" aria-selected={sdk === "otlp"} onClick={() => setSdk("otlp")}>OpenTelemetry</button>
            <button type="button" role="tab" aria-selected={sdk === "vercel"} onClick={() => setSdk("vercel")}>Vercel AI SDK</button>
            <button type="button" role="tab" aria-selected={sdk === "openinference"} onClick={() => setSdk("openinference")}>OpenInference</button>
          </div>
          <CopyButton text={current} />
        </div>
        <pre tabIndex={0} lang="en">{current}</pre>
      </div>
      <p className="l-connect-note">
        {tr("It also reads {0}.", new Intl.ListFormat(lang).format(["OpenInference", "OpenLLMetry", "Vercel AI SDK"]))}
      </p>
    </div>
  );
}

export function Landing() {
  const title = tr("You fixed one case. Which one did you break?");
  useTitle(`${title} - TraceBench`);
  useFailedSignIn();

  return (
    <div className="landing">
      <a className="l-skip" href="#content">{tr("Skip to content")}</a>
      <header className="l-top">
        <div className="l-wide">
          <Logo />
          <nav aria-label={tr("Main")}>
            <a href="#failure">{tr("From failure to test")}</a>
            <a href="#ci">CI</a>
            <a href="#agent">{tr("Your agent")}</a>
          </nav>
          <Languages />
          <Enter className="l-button l-plain l-small" />
        </div>
      </header>

      <main id="content">
        <div className="l-hero">
          <div className="l-wide">
            <h1>{title.split(/(?<=\.) /).map((sentence) => <span key={sentence}>{sentence} </span>)}</h1>
            <div className="l-lede">
              <p>{tr("Change your agent's prompt and TraceBench runs all its tests again. You see what you fixed and what you broke before your customers do.")}</p>
              <div className="l-actions">
                <Enter />
                <a className="l-button l-plain" href="#agent">{tr("Connect your agent")}</a>
              </div>
            </div>
            <Demo />
          </div>
        </div>

        <Reveal id="failure" className="l-band l-band-alt">
          <div className="l-wide l-section">
            <div className="l-text l-text-split">
              <h2>{tr("Turn a failed run into a test")}</h2>
              <p>{tr("Open the run that went wrong and choose “Create test”. The message, the prompt and the calls are already filled in. You say what should have happened.")}</p>
            </div>
            <FromFailure />
          </div>
        </Reveal>

        <Reveal id="ci" className="l-band">
          <div className="l-wide l-section l-split">
            <div className="l-text">
              <h2>{tr("If it breaks something, you know before merging")}</h2>
              <p>{tr("The tests live in your repository and run with a single binary. If a change breaks one, the check fails and the report is ready for your pull request.")}</p>
            </div>
            <Ci />
          </div>
        </Reveal>

        <Reveal id="agent" className="l-band l-band-alt">
          <div className="l-wide l-section l-split">
            <div className="l-text">
              <h2>{tr("Connect your agent")}</h2>
              <p>{tr("If it exports OpenTelemetry, set these variables and its runs arrive here.")}</p>
            </div>
            <ConnectPanel />
          </div>
        </Reveal>

        <div className="l-end">
          <div className="l-wide">
            <h2>{tr("Try the refund store example")}</h2>
            <div className="l-lede">
              <p>{tr("The example is ready and its simulated model is free. To run your own projects with Claude, add your API key: it is stored encrypted.")}</p>
              <Enter />
              <p className="l-note">{tr("TraceBench only reads your public profile.")}</p>
            </div>
          </div>
        </div>
      </main>

      <footer className="l-foot">
        <div className="l-wide"><Logo /><Languages /></div>
      </footer>
    </div>
  );
}

/** For whoever opens a page of the app without a session. They come back to it afterwards. */
export function SignIn() {
  const joining = location.pathname.startsWith("/join/");
  const title = joining ? tr("Sign in to join the team") : tr("Sign in to continue");
  useTitle(`${title} - TraceBench`);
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
