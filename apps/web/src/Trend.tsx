import type { CSSProperties } from "react";
import { tr } from "./i18n";

export type Point = { n: number; passing: number; total: number };

const rate = (p: Point) => (p.total > 0 ? p.passing / p.total : 0);
const x = (i: number, count: number) => (count > 1 ? (i / (count - 1)) * 100 : 50);
const line = (points: Point[]) => points.map((p, i) => `${i ? "L" : "M"}${x(i, points.length).toFixed(2)} ${((1 - rate(p)) * 100).toFixed(2)}`).join("");

/** How the latest versions did, at a glance, next to a number that says it in full. */
export function Spark({ points }: { points: Point[] }) {
  const ran = points.filter((p) => p.total > 0);
  if (ran.length < 2) return null;
  return (
    <svg className="spark" viewBox="0 -8 100 116" preserveAspectRatio="none" aria-hidden="true">
      <path d={line(ran)} vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

const SHOWN = 30;

/** The share of tests that pass in each version. The results table below has the same numbers. */
export function Trend({ points, onPick }: { points: Point[]; onPick: (n: number) => void }) {
  const ran = points.filter((p) => p.total > 0).slice(-SHOWN);
  if (ran.length < 3) return null; // with two, the summary already says it
  return (
    <figure className="trend">
      <figcaption>{tr("Tests that pass, by version")}</figcaption>
      <div className="trend-plot">
        <span className="trend-max">100%</span>
        <span className="trend-min">0%</span>
        <div className="trend-area">
          <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true"><path d={line(ran)} vectorEffect="non-scaling-stroke" /></svg>
          {ran.map((p, i) => (
            <button
              key={p.n}
              type="button"
              data-last={i === ran.length - 1 || undefined}
              data-side={i < ran.length / 3 ? "start" : i >= (ran.length * 2) / 3 ? "end" : undefined}
              style={{ "--x": `${x(i, ran.length)}%`, "--y": rate(p), "--w": `${100 / ran.length}%` } as CSSProperties}
              onClick={() => onPick(p.n)}
              aria-label={tr("v{0}: {1} of {2} pass. See its prompt", p.n, p.passing, p.total)}
            >
              <i />
              <span aria-hidden="true"><b>{p.passing}/{p.total}</b> v{p.n}</span>
            </button>
          ))}
          <b className="trend-now" aria-hidden="true" style={{ "--y": rate(ran.at(-1)!) } as CSSProperties}>{Math.round(rate(ran.at(-1)!) * 100)}%</b>
        </div>
      </div>
      <p className="trend-ends" aria-hidden="true"><span>v{ran[0]!.n}</span><span>v{ran.at(-1)!.n}</span></p>
    </figure>
  );
}
