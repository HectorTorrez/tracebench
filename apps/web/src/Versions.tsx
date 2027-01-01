import { Link } from "@tanstack/react-router";
import { useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { type Bench, modelOf, ms, passed, type Version } from "./api";
import { useUpdateVersion } from "./data/projects";
import { useCreateShare } from "./data/shares";
import { diffLines } from "./diff";
import { compareOutcome, type Outcome, versionTotals } from "./results";
import { Meta } from "./Share";
import { Capped, Icon, Modal, ModalClose, Picker } from "./ui";
import { tr } from "./i18n";

export function PromptDiff({ from, to }: { from: string; to: string }) {
  const lines = useMemo(() => diffLines(from, to), [from, to]);
  if (from === to) return <><p className="fine">{tr("Both prompts are the same.")}</p><pre tabIndex={0}>{to || tr("No prompt")}</pre></>;
  return (
    <div className="diff" tabIndex={0} role="group" aria-label={tr("What changed in the prompt")}>
      {lines.map((l, i) => (
        <div key={i} data-kind={l.kind}>
          <span aria-hidden="true">{l.kind === "add" ? "+" : l.kind === "del" ? "−" : ""}</span>
          <p>
            {l.kind !== "same" && <span className="sr-only">{l.kind === "add" ? tr("Added:") : tr("Removed:")} </span>}
            {l.parts.map((p, k) => (p.kind === "same" ? p.text : <mark key={k}>{p.text}</mark>))}
            {l.parts.every((p) => p.text === "") && "\u00a0"}
          </p>
        </div>
      ))}
    </div>
  );
}

function versionAvgMs(v: Version): number {
  const vals = Object.values(v.results);
  if (vals.length === 0) return 0;
  let total = 0;
  let count = 0;
  for (const t of vals) {
    const s = v.stats?.[t.caseId!];
    total += s ? s.durationMs : t.durationMs;
    count += s ? s.total : 1;
  }
  return count > 0 ? total / count : 0;
}

function versionCostUsd(v: Version): number {
  let total = 0;
  for (const t of Object.values(v.results)) {
    const s = v.stats?.[t.caseId!];
    total += s ? s.costUsd : t.costUsd;
  }
  return total;
}

export function Versions({ bench, n, editing, onUse, onClose }: {
  bench: Bench;
  n: number;
  editing: string;
  onUse: (v: Version) => void;
  onClose: () => void;
}) {
  const { versions } = bench;
  const { cases } = bench.project;
  const pinned = versions.find((v) => v.meta?.pinned);
  const [to, setTo] = useState(n);
  const [from, setFrom] = useState(() => (pinned && pinned.n !== n ? pinned.n : undefined) ?? versions[versions.findIndex((v) => v.n === n) - 1]?.n ?? versions.find((v) => v.n !== n)?.n);
  const a = versions.find((v) => v.n === from);
  const b = versions.find((v) => v.n === to) ?? versions.at(-1);
  const updateVersion = useUpdateVersion(bench.project.id);
  const [label, setLabel] = useState(b?.meta?.label ?? "");
  useEffect(() => {
    setLabel(b?.meta?.label ?? "");
  }, [b?.id, b?.meta?.label]);
  const shareVersion = useCreateShare({
    onSuccess: (res) => {
      const full = `${location.origin}${res.url}`;
      navigator.clipboard?.writeText(full).then(
        () => toast.success(tr("Share link copied"), { description: full }),
        () => toast(tr("Share link created"), { description: full }),
      );
    },
  });
  if (!b) return null;
  const kinds = new Map(cases.map((c) => [c.id, compareOutcome(a?.results[c.id], b.results[c.id])]));
  const having = (kind: Outcome) => cases.filter((c) => kinds.get(c.id) === kind);

  const aMs = a ? versionAvgMs(a) : 0;
  const bMs = versionAvgMs(b);
  const msPct = a && aMs > 0 ? Math.round(((bMs - aMs) / aMs) * 100) : 0;
  const aCost = a ? versionCostUsd(a) : 0;
  const bCost = versionCostUsd(b);
  const costDelta = a ? bCost - aCost : 0;

  const side = (v: Version, other: number | undefined, change: (n: number) => void, labelText: string) => {
    const ran = cases.flatMap((c) => v.results[c.id] ?? []);
    const totals = versionTotals(bench, v);
    return (
      <section aria-label={labelText}>
        <Picker
          aria-label={labelText}
          value={String(v.n)}
          onChange={(x) => change(Number(x))}
          options={versions.map((o) => {
            const m = [...new Set(Object.values(o.results).map(modelOf))].map((x) => x.replace(" (simulated)", "")).join(", ");
            const tag = [o.meta?.pinned && tr("baseline"), o.meta?.label].filter(Boolean).join(" · ");
            const suffix = [tag, m].filter(Boolean).join(" — ");
            return { value: String(o.n), label: suffix ? `v${o.n} (${suffix})` : `v${o.n}`, disabled: o.n === other };
          }).reverse()}
        />
        <p className="fine facts">
          <span>{tr("{0} of {1} pass", ran.filter(passed).length, ran.length)}</span>
          {totals.time !== "–" && <span>{totals.time}</span>}
          {totals.cost && <span>{totals.cost}</span>}
          <Meta meta={v.meta} />
        </p>
        {v.text.trim() === editing.trim()
          ? <p className="fine in-editor"><Icon name="pass" /> {tr("In the editor")}</p>
          : <ModalClose variant="outline" size="sm" onClick={() => onUse(v)}>{tr("Use this prompt")}<span className="sr-only"> (v{v.n})</span></ModalClose>}
      </section>
    );
  };
  const KINDS = { broke: tr("Broke: {0}", having("broke").length), fixed: tr("Fixed: {0}", having("fixed").length), failing: tr("Still failing: {0}", having("failing").length), passing: tr("Pass in both: {0}", having("passing").length) };
  const present = (Object.keys(KINDS) as (keyof typeof KINDS)[]).filter((k) => having(k).length > 0);
  const icon = (kind: Outcome) => <Icon name={kind === "fixed" || kind === "passing" ? "pass" : "fail"} />;

  return (
    <Modal wide title={a ? tr("Compare v{0} with v{1}", a.n, b.n) : tr("Prompt of v{0}", b.n)} onClose={onClose}>
      <div className="form versions">
        <div className="versus">
          {a && side(a, b.n, setFrom, tr("From"))}
          {side(b, a?.n, setTo, a ? tr("To") : tr("Version"))}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Input
            className="h-8 max-w-56"
            maxLength={48}
            aria-label={tr("Version label")}
            placeholder={tr("Label v{0} (e.g. prod, baseline)", b.n)}
            value={label}
            onChange={(e) => setLabel(e.target.value)}
          />
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={updateVersion.isPending || label.trim() === (b.meta?.label ?? "")}
            onClick={() => updateVersion.mutate({ vid: b.id, label: label.trim() }, { onSuccess: () => toast.success(tr("Version label saved")) })}
          >
            {tr("Save label")}
          </Button>
          <Button
            type="button"
            variant={b.meta?.pinned ? "default" : "outline"}
            size="sm"
            disabled={updateVersion.isPending}
            onClick={() => updateVersion.mutate({ vid: b.id, pinned: !b.meta?.pinned }, {
              onSuccess: () => toast.success(b.meta?.pinned ? tr("Baseline unpinned") : tr("v{0} pinned as baseline", b.n)),
            })}
          >
            {b.meta?.pinned ? tr("Unpin baseline") : tr("Pin as baseline")}
          </Button>
          {a && (Math.abs(msPct) >= 5 || Math.abs(costDelta) >= 0.0001) && (
            <span className="fine ml-auto">
              {Math.abs(msPct) >= 5 && (
                <span className={msPct > 0 ? "text-bad" : "text-good"}>
                  {msPct > 0 ? `↑ ${msPct}%` : `↓ ${Math.abs(msPct)}%`} {tr("latency")}
                </span>
              )}
              {Math.abs(msPct) >= 5 && Math.abs(costDelta) >= 0.0001 && " · "}
              {Math.abs(costDelta) >= 0.0001 && (
                <span className={costDelta > 0 ? "text-bad" : "text-good"}>
                  {costDelta > 0 ? `+$${costDelta.toFixed(4)}` : `-$${Math.abs(costDelta).toFixed(4)}`}
                </span>
              )}
            </span>
          )}
        </div>
        <section>
          <h3>{a ? tr("What changed in the prompt") : tr("Prompt")}</h3>
          {a ? <PromptDiff from={a.text} to={b.text} /> : <pre tabIndex={0}>{b.text || tr("No prompt")}</pre>}
        </section>
        {a && present.filter((k) => k !== "passing").map((k) => (
          <section key={k} className="outcome" data-kind={k}>
            <h3>{icon(k)} {KINDS[k]}</h3>
            <ul>
              <Capped items={having(k)} limit={8}>{(c) => {
                const ta = a.results[c.id];
                const tb = b.results[c.id];
                const dMs = ta && tb ? tb.durationMs - ta.durationMs : 0;
                return (
                  <li key={c.id}>
                    <span>
                      {c.title}
                      {ta && tb && Math.abs(dMs) >= 100 && (
                        <small className="ml-2 opacity-70">{dMs > 0 ? `+${ms(dMs)}` : `-${ms(Math.abs(dMs))}`}</small>
                      )}
                    </span>
                    {[a, b].map((v) => {
                      const s = v.stats?.[c.id];
                      const tally = s && s.total > 1 ? ` (${s.passed}/${s.total})` : "";
                      return <Link key={v.id} to="/traces/$id" params={{ id: v.results[c.id]!.id }} aria-label={tr("{0}: run in v{1}", c.title, v.n)}>v{v.n}{tally}</Link>;
                    })}
                  </li>
                );
              }}</Capped>
            </ul>
          </section>
        ))}
        {a && having("passing").length > 0 && <p className="fine">{KINDS.passing}</p>}
        {a && having("unknown").length > 0 && <p className="fine">{tr("Can't be compared: {0}. They didn't run in both versions, or the test, the tools or the model changed in between.", having("unknown").length)}</p>}
        <footer>
          <Button type="button" variant="outline" disabled={shareVersion.isPending} onClick={() => shareVersion.mutate({ kind: "version", targetId: String(b.id), projectId: bench.project.id })}>
            <Icon name="share" /> {tr("Share v{0}", b.n)}
          </Button>
          <ModalClose variant="outline">{tr("Close")}</ModalClose>
        </footer>
      </div>
    </Modal>
  );
}
