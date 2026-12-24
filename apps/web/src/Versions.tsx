import { useMutation } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useMemo, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { ago, api, type Bench, modelOf, passed, type Version } from "./api";
import { diffLines } from "./diff";
import { compareOutcome, type Outcome, versionTotals } from "./results";
import { MetaBadges } from "./Share";
import { Icon, Modal, ModalClose, Picker } from "./ui";
import { tr } from "./i18n";

/** What changed from one prompt to another, line by line. */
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

/** The prompt of a version and what it changed in the tests, next to any other version. */
export function Versions({ bench, n, editing, onUse, onClose }: {
  bench: Bench;
  n: number;
  /** The text in the editor now. */
  editing: string;
  onUse: (v: Version) => void;
  onClose: () => void;
}) {
  const { versions } = bench;
  const { cases } = bench.project;
  const [to, setTo] = useState(n);
  const [from, setFrom] = useState(() => versions[versions.findIndex((v) => v.n === n) - 1]?.n ?? versions.find((v) => v.n !== n)?.n);
  const a = versions.find((v) => v.n === from);
  const b = versions.find((v) => v.n === to) ?? versions.at(-1);
  const shareVersion = useMutation({
    mutationFn: (v: Version) => api.createShare({ kind: "version", targetId: String(v.id), projectId: bench.project.id }),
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

  const side = (v: Version, other: number | undefined, change: (n: number) => void, label: string) => {
    const ran = cases.flatMap((c) => v.results[c.id] ?? []);
    const totals = versionTotals(bench, v);
    const model = [...new Set(ran.map(modelOf))].map((m) => m.replace(" (simulated)", "")).join(", ");
    return (
      <section aria-label={label}>
        <Picker
          aria-label={label}
          value={String(v.n)}
          onChange={(x) => change(Number(x))}
          options={versions.map((o) => {
            const m = [...new Set(Object.values(o.results).map(modelOf))].map((x) => x.replace(" (simulated)", "")).join(", ");
            return { value: String(o.n), label: m ? `v${o.n} · ${m}` : `v${o.n}`, disabled: o.n === other };
          }).reverse()}
        />
        <p className="fine">
          {tr("{0} of {1} pass", ran.filter(passed).length, ran.length)}
          {model ? ` · ${model}` : ""}
          {totals.time !== "–" ? ` · ${totals.time}` : ""}
          {totals.cost ? ` · ${totals.cost}` : ""}
          {`, ${ago(v.createdAt)}`}
        </p>
        <MetaBadges meta={v.meta} />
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
        {a && present.length > 0 && <ul className="tallies">{present.map((k) => <li key={k} data-kind={k}>{icon(k)} {KINDS[k]}</li>)}</ul>}
        <section>
          <h3>{a ? tr("What changed in the prompt") : tr("Prompt")}</h3>
          {a ? <PromptDiff from={a.text} to={b.text} /> : <pre tabIndex={0}>{b.text || tr("No prompt")}</pre>}
        </section>
        {a && present.filter((k) => k !== "passing").map((k) => (
          <section key={k} className="outcome" data-kind={k}>
            <h3>{icon(k)} {KINDS[k]}</h3>
            <ul>
              {having(k).map((c) => (
                <li key={c.id}>
                  <span>{c.title}</span>
                  {[a, b].map((v) => {
                    const s = v.stats?.[c.id];
                    const tally = s && s.total > 1 ? ` (${s.passed}/${s.total})` : "";
                    return <Link key={v.id} to="/traces/$id" params={{ id: v.results[c.id]!.id }} aria-label={tr("{0}: run in v{1}", c.title, v.n)}>v{v.n}{tally}</Link>;
                  })}
                </li>
              ))}
            </ul>
          </section>
        ))}
        {a && having("unknown").length > 0 && <p className="fine">{tr("Can't be compared: {0}. They didn't run in both versions, or the test, the tools or the model changed in between.", having("unknown").length)}</p>}
        <footer>
          <Button type="button" variant="outline" disabled={shareVersion.isPending} onClick={() => shareVersion.mutate(b)}>
            <Icon name="share" /> {tr("Share v{0}", b.n)}
          </Button>
          <ModalClose variant="outline">{tr("Close")}</ModalClose>
        </footer>
      </div>
    </Modal>
  );
}
