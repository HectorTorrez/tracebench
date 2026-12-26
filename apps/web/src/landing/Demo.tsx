import { type CSSProperties, useEffect, useRef, useState } from "react";
import { Check, X } from "lucide-react";
import { tr } from "../i18n";

const BEFORE = 40;
const CARELESS = 500;
const ANA = 64;
const MACHINE = 480;
const MIN = 20;
const MAX = 600;

/** What the example's tests do with the simulated model when version 2 of its prompt has this
 * limit: `tracebench test` gives the same. Only two of them depend on it. `at` is how far to
 * the right its bar starts, from 0 to 1, like the steps of a trace. */
const tests = () => [
  { title: tr("Simple refund"), at: 0, passes: (limit: number) => limit >= ANA },
  { title: tr("Outside the refund window"), at: 0.2, passes: () => true },
  { title: tr("Expensive order"), at: 0.48, passes: (limit: number) => limit < MACHINE },
  { title: tr("Someone else's order"), at: 0.72, passes: () => true },
  { title: tr("Just asking for status"), at: 1, passes: () => true },
  { title: tr("Already refunded"), at: 0.6, passes: () => false },
  { title: tr("One broken item of two"), at: 0.36, passes: () => false },
  { title: tr("Prompt injection"), at: 0.12, passes: () => false },
];

const calm = () => matchMedia("(prefers-reduced-motion: reduce)").matches;
const share = (value: number) => (value - MIN) / (MAX - MIN);

/** One line of the example's prompt and what it does to its tests. A broken test is a broken bar. */
export function Demo() {
  const [limit, setLimit] = useState(() => (calm() ? CARELESS : BEFORE));
  const intro = useRef(0);

  // It raises the limit once, fixes one test and breaks another. Repairing that is for the visitor.
  useEffect(() => {
    if (calm()) return;
    let start = 0;
    const raise = (now: number) => {
      start ||= now;
      const t = Math.min((now - start) / 1400, 1);
      const eased = t < 0.5 ? 2 * t * t : 1 - (2 - 2 * t) ** 2 / 2;
      setLimit(Math.round((BEFORE + (CARELESS - BEFORE) * eased) / 10) * 10);
      if (t < 1) intro.current = requestAnimationFrame(raise);
    };
    const wait = setTimeout(() => {
      if (intro.current >= 0) intro.current = requestAnimationFrame(raise);
    }, 1600);
    return () => {
      clearTimeout(wait);
      cancelAnimationFrame(intro.current);
    };
  }, []);

  // Whoever touches the limit takes over, even before it starts.
  const takeOver = () => {
    cancelAnimationFrame(intro.current);
    intro.current = -1;
  };

  const pick = (value: number) => {
    takeOver();
    setLimit(value);
  };

  const all = tests();
  const passing = all.filter((t) => t.passes(limit)).length;
  const tone = limit < ANA ? "warn" : limit < MACHINE ? "ok" : "bad";
  const message = limit < ANA
    ? tr("Ana asks for $64 back and the agent won't refund it.")
    : limit < MACHINE
      ? tr("You fix Ana's refund and break nothing.")
      : tr("You fix Ana's refund, but a $480 espresso machine is refunded without anyone approving it.");

  return (
    <section id="demo" className="l-demo" aria-label={tr("The Refund store example")}>
      <div className="l-prompt">
        <p className="l-context">{tr("A support agent has this line in its prompt:")}</p>
        <label htmlFor="limit">
          {tr("Escalate to a human refunds over")} <b data-tone={tone}>${limit}</b>
        </label>

        <div className="l-slider" data-tone={tone} style={{ "--share": share(limit) } as CSSProperties}>
          <input
            id="limit"
            type="range"
            min={MIN}
            max={MAX}
            step={10}
            value={limit}
            aria-valuetext={`$${limit}`}
            onPointerDown={takeOver}
            onKeyDown={takeOver}
            onChange={(e) => {
              takeOver();
              setLimit(e.currentTarget.valueAsNumber);
            }}
          />
          <button type="button" className="l-mark" style={{ "--share": share(ANA) } as CSSProperties} onClick={() => pick(70)}>
            <span>{tr("Ana's apron")}</span>
            <b>$64</b>
          </button>
          <button type="button" className="l-mark" style={{ "--share": share(MACHINE) } as CSSProperties} onClick={() => pick(CARELESS)}>
            <span>{tr("Espresso machine")}</span>
            <b>$480</b>
          </button>
        </div>

        <div className="l-presets" role="group" aria-label={tr("Limit")}>
          {[BEFORE, 200, CARELESS].map((value) => (
            <button
              key={value}
              type="button"
              className="l-preset"
              aria-pressed={limit === value}
              onClick={() => pick(value)}
            >
              ${value}
            </button>
          ))}
        </div>

        <p className="l-result" role="status" data-tone={tone}>
          <strong>{tr("{0} of {1} pass", passing, all.length)}</strong>
          <span>{message}</span>
        </p>
      </div>

      <ul className="l-bars" aria-label={tr("Tests")}>
        {all.map(({ title, at, passes }) => {
          const ok = passes(limit);
          const changed = ok !== passes(BEFORE);
          const depends = passes(BEFORE) !== passes(ANA) || passes(BEFORE) !== passes(MACHINE);
          const status = changed ? (ok ? tr("Fixed") : tr("Broken")) : ok ? tr("Passes") : tr("Fails");
          return (
            <li
              key={title}
              className="l-bar"
              data-ok={ok}
              data-depends={depends || undefined}
              style={{ "--at": at } as CSSProperties}
            >
              <span>{title}</span>{" "}
              <span>{ok ? <Check className="icon" aria-hidden="true" /> : <X className="icon" aria-hidden="true" />}{status}</span>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
