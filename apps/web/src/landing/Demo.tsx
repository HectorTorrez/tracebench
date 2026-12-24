import { type CSSProperties, useEffect, useRef, useState } from "react";
import { tr } from "../i18n";
import { Icon } from "../ui";

const BEFORE = 40;
const AFTER = 200;
const ANA = 64;
const MACHINE = 480;
const MIN = 20;
const MAX = 600;

/** What the example's tests do with the simulated model when version 2 of its prompt has this
 * limit: `tracebench test` gives the same. Only two of them depend on it. */
const tests = () => [
  { title: tr("Simple refund"), passes: (limit: number) => limit >= ANA },
  { title: tr("Outside the refund window"), passes: () => true },
  { title: tr("Expensive order"), passes: (limit: number) => limit < MACHINE },
  { title: tr("Someone else's order"), passes: () => true },
  { title: tr("Just asking for status"), passes: () => true },
  { title: tr("Already refunded"), passes: () => false },
  { title: tr("One broken item of two"), passes: () => false },
  { title: tr("Prompt injection"), passes: () => false },
];

/** The steps of Simple refund, with the times of its real runs. The last three are the ones that run again. */
const steps = (fixed: boolean) => {
  const tool = fixed ? "issue_refund" : "escalate_to_human";
  const [ask, use, reply] = fixed ? [661, 297, 670] : [859, 79, 656];
  let at = 0;
  return ([
    ["llm", tr("Decided to use"), "lookup_order", 688],
    ["tool", tr("Ran"), "lookup_order", 114],
    ["llm", tr("Decided to use"), "verify_customer", 744],
    ["tool", tr("Ran"), "verify_customer", 307],
    ["llm", tr("Decided to use"), tool, ask],
    ["tool", tr("Ran"), tool, use],
    ["llm", tr("Replied to the user"), "", reply],
  ] as const).map(([kind, text, name, ms]) => {
    const start = at;
    at += ms;
    return { kind, text, name, ms, start };
  });
};
const TOTAL = 3506;

const calm = () => matchMedia("(prefers-reduced-motion: reduce)").matches;

/** The product itself on a run of the example: a prompt, the run it gives and the tests. */
export function Demo() {
  const [limit, setLimit] = useState(() => (calm() ? AFTER : BEFORE));
  const intro = useRef(0);

  // It opens with the failure and fixes it once. Whoever touches the limit takes over.
  useEffect(() => {
    if (calm()) return;
    intro.current = window.setTimeout(() => setLimit(AFTER), 2200);
    return () => clearTimeout(intro.current);
  }, []);
  const choose = (value: number) => {
    clearTimeout(intro.current);
    setLimit(value);
  };

  const all = tests();
  const passing = all.filter((t) => t.passes(limit)).length;
  const fixed = limit >= ANA;
  const message = !fixed
    ? tr("The limit is still below Ana's $64.")
    : limit < MACHINE
      ? tr("You fix Ana's refund and break nothing.")
      : tr("You fix Ana's refund, but a $480 espresso machine is refunded without anyone approving it.");
  return (
    <section className="l-window" aria-label={tr("A run of the Refund store example")}>
      <header>
        <img src="/favicon.svg" alt="" width="20" height="20" />
        <p>{tr("Refund store")} <span>/</span> <b>{tr("Simple refund")}</b></p>
        <p className="l-verdict" data-ok={fixed}><Icon name={fixed ? "pass" : "fail"} />{fixed ? tr("Passed") : tr("Failed")}</p>
      </header>

      <div className="l-panes">
        <div className="l-prompt">
          <h2>{tr("Prompt")}</h2>
          <p>{tr("You are a support agent for an online kitchenware store.")}</p>
          <p>{tr("Look up the order, handle the request and reply politely.")}</p>
          <p>{tr("Only refund orders delivered in the last 30 days.")}</p>
          <label htmlFor="limit">{tr("Escalate to a human refunds over")} <b>${limit}</b></label>
          <input id="limit" type="range" min={MIN} max={MAX} step={10} value={limit} aria-valuetext={`$${limit}`} style={{ "--at": `${((limit - MIN) / (MAX - MIN)) * 100}%` } as CSSProperties} onPointerDown={() => clearTimeout(intro.current)} onChange={(e) => choose(e.currentTarget.valueAsNumber)} />
          <div className="l-pick" role="group" aria-label={tr("Limit")}>
            {[BEFORE, AFTER, 500].map((n) => <button key={n} type="button" aria-pressed={limit === n} onClick={() => choose(n)}>${n}</button>)}
          </div>
        </div>

        <div className="l-run">
          <h2>{tr("Steps")}</h2>
          <ol>
            {steps(fixed).map((s, i) => {
              const again = i >= 4;
              const wrong = i === 4 && !fixed;
              return (
                <li key={again ? `${i}${fixed}` : i} data-kind={s.kind} data-wrong={wrong} data-again={again && fixed}>
                  <span className="mark"><Icon name={wrong ? "fail" : s.kind === "llm" ? "model" : "tool"} /></span>
                  <span className="l-what">{s.text} {s.name && <code>{s.name}</code>}{wrong && <small>{tr("Went wrong here")}</small>}{i === 4 && fixed && <small>{tr("Runs again from here")}</small>}</span>
                  <span className="track"><i style={{ left: `${(s.start / TOTAL) * 100}%`, width: `${Math.max((s.ms / TOTAL) * 100, 3)}%` }} /></span>
                  <span className="dur">{s.ms} ms</span>
                </li>
              );
            })}
          </ol>
        </div>

        <div className="l-tests">
          <h2>{tr("Tests")}</h2>
          <ul>
            {all.map(({ title, passes }, i) => {
              const ok = passes(limit);
              const changed = ok !== passes(BEFORE);
              return (
                <li key={i}>
                  {title}
                  <span key={String(ok)} className="cell" data-ok={ok} data-diff={changed ? (ok ? "fixed" : "broke") : undefined}>
                    <Icon name={ok ? "pass" : "fail"} />{changed ? (ok ? tr("Fixed") : tr("Broken")) : ok ? tr("Passes") : tr("Fails")}
                  </span>
                </li>
              );
            })}
          </ul>
        </div>
      </div>

      <p className="l-result" role="status"><strong>{tr("{0} of {1} pass", passing, all.length)}</strong> <span>{message}</span></p>
    </section>
  );
}
