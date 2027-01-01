import { type CSSProperties, useState } from "react";
import { ms } from "./api";
import { tr } from "./i18n";

export type Point = { n: number; passing: number; total: number; avgMs?: number; costUsd?: number };
type Metric = "pass" | "latency" | "cost";

const x = (i: number, count: number) => (count > 1 ? (i / (count - 1)) * 100 : 50);

const SHOWN = 30;

export function Trend({ points, columns, onPick }: { points: Point[]; columns: number; onPick: (n: number) => void }) {
  const ran = points.filter((p) => p.total > 0).slice(-SHOWN);
  const [metric, setMetric] = useState<Metric>("pass");
  if (ran.length <= columns) return null;
  const hasCost = ran.some((p) => (p.costUsd ?? 0) > 0);
  const active: Metric = metric === "cost" && !hasCost ? "pass" : metric;
  const valueOf = (p: Point) =>
    active === "pass" ? (p.total > 0 ? p.passing / p.total : 0)
    : active === "latency" ? (p.avgMs ?? 0)
    : (p.costUsd ?? 0);
  const maxVal = active === "pass" ? 1 : Math.max(...ran.map(valueOf), 1e-9);
  const norm = (p: Point) => Math.min(1, Math.max(0, valueOf(p) / maxVal));
  const path = ran.map((p, i) => `${i ? "L" : "M"}${x(i, ran.length).toFixed(2)} ${((1 - norm(p)) * 100).toFixed(2)}`).join("");
  const maxLabel = active === "pass" ? "100%" : active === "latency" ? ms(maxVal) : `$${maxVal.toFixed(4)}`;
  const minLabel = active === "pass" ? "0%" : active === "latency" ? "0 ms" : "$0";
  const caption = active === "pass" ? tr("Tests that pass, by version") : active === "latency" ? tr("Average latency, by version") : tr("Total cost, by version");

  return (
    <figure className="trend">
      <div className="flex items-center justify-between gap-2">
        <figcaption>{caption}</figcaption>
        <div className="flex items-center gap-1 text-xs" role="group" aria-label={tr("Chart metric")}>
          <button type="button" className={active === "pass" ? "underline font-medium" : "opacity-60 hover:opacity-100"} onClick={() => setMetric("pass")}>{tr("Pass")}</button>
          <span aria-hidden="true">·</span>
          <button type="button" className={active === "latency" ? "underline font-medium" : "opacity-60 hover:opacity-100"} onClick={() => setMetric("latency")}>{tr("Latency")}</button>
          {hasCost && (
            <>
              <span aria-hidden="true">·</span>
              <button type="button" className={active === "cost" ? "underline font-medium" : "opacity-60 hover:opacity-100"} onClick={() => setMetric("cost")}>{tr("Cost")}</button>
            </>
          )}
        </div>
      </div>
      <div className="trend-plot">
        <span className="trend-max">{maxLabel}</span>
        <span className="trend-min">{minLabel}</span>
        <div className="trend-area">
          <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true"><path d={path} vectorEffect="non-scaling-stroke" /></svg>
          {ran.map((p, i) => {
            const readout = active === "pass" ? `${p.passing}/${p.total}` : active === "latency" ? ms(p.avgMs ?? 0) : `$${(p.costUsd ?? 0).toFixed(4)}`;
            return (
              <button
                key={p.n}
                type="button"
                data-edge={i === 0 ? "start" : i === ran.length - 1 ? "end" : undefined}
                data-side={i < ran.length / 3 ? "start" : i >= (ran.length * 2) / 3 ? "end" : undefined}
                style={{ "--x": `${x(i, ran.length)}%`, "--y": norm(p), "--w": `${100 / ran.length}%` } as CSSProperties}
                onClick={() => onPick(p.n)}
                aria-label={tr("v{0}: {1} of {2} pass. See its prompt", p.n, p.passing, p.total)}
              >
                <i />
                <span aria-hidden="true"><b>{readout}</b> v{p.n}</span>
              </button>
            );
          })}
        </div>
      </div>
      <p className="trend-ends" aria-hidden="true"><span>v{ran[0]!.n}</span><span>v{ran.at(-1)!.n}</span></p>
    </figure>
  );
}
