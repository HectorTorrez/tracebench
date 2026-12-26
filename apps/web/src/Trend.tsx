import type { CSSProperties } from "react";
import { tr } from "./i18n";

export type Point = { n: number; passing: number; total: number };

const rate = (p: Point) => (p.total > 0 ? p.passing / p.total : 0);
const x = (i: number, count: number) => (count > 1 ? (i / (count - 1)) * 100 : 50);
const line = (points: Point[]) => points.map((p, i) => `${i ? "L" : "M"}${x(i, points.length).toFixed(2)} ${((1 - rate(p)) * 100).toFixed(2)}`).join("");

const SHOWN = 30;

/** The share of tests that pass in each version, once there are more than the table below shows. */
export function Trend({ points, columns, onPick }: { points: Point[]; columns: number; onPick: (n: number) => void }) {
  const ran = points.filter((p) => p.total > 0).slice(-SHOWN);
  if (ran.length <= columns) return null;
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
              data-edge={i === 0 ? "start" : i === ran.length - 1 ? "end" : undefined}
              data-side={i < ran.length / 3 ? "start" : i >= (ran.length * 2) / 3 ? "end" : undefined}
              style={{ "--x": `${x(i, ran.length)}%`, "--y": rate(p), "--w": `${100 / ran.length}%` } as CSSProperties}
              onClick={() => onPick(p.n)}
              aria-label={tr("v{0}: {1} of {2} pass. See its prompt", p.n, p.passing, p.total)}
            >
              <i />
              <span aria-hidden="true"><b>{p.passing}/{p.total}</b> v{p.n}</span>
            </button>
          ))}
        </div>
      </div>
      <p className="trend-ends" aria-hidden="true"><span>v{ran[0]!.n}</span><span>v{ran.at(-1)!.n}</span></p>
    </figure>
  );
}
