import { Link } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { api, type Bench, modelOf, passed, type Version } from "./api";
import { sync } from "./data/sync";
import { tr } from "./i18n";
import { versionTotals } from "./results";
import { Icon, Modal, ModalClose } from "./ui";

function primaryModel(v: Version): string {
  const models = [...new Set(Object.values(v.results).map(modelOf))];
  return models.join(", ").replace(" (simulated)", "");
}

export function ModelMatrix({ bench, prompt, models, caseIds, onClose }: {
  bench: Bench;
  prompt: string;
  models: string[];
  caseIds?: string[];
  onClose: () => void;
}) {
  const client = useQueryClient();
  const [picked, setPicked] = useState<string[]>(() => models.slice(0, Math.min(3, models.length)));
  const [running, setRunning] = useState<{ index: number; total: number; model: string } | null>(null);
  const [error, setError] = useState("");

  const matching = useMemo(() => {
    const trimmed = prompt.trim();
    const byModel = new Map<string, Version>();
    for (const v of bench.versions) {
      if (v.text.trim() !== trimmed) continue;
      const m = primaryModel(v);
      if (m) byModel.set(m, v);
    }
    return [...byModel.entries()];
  }, [bench.versions, prompt]);

  const toggle = (m: string, on: boolean) => {
    setPicked((old) => (on ? (old.includes(m) ? old : [...old, m]) : old.filter((x) => x !== m)));
  };

  const runMatrix = async () => {
    if (picked.length < 2 || running) return;
    setError("");
    for (let i = 0; i < picked.length; i++) {
      const m = picked[i]!;
      setRunning({ index: i + 1, total: picked.length, model: m });
      try {
        await api.addVersion(bench.project.id, prompt, 1, m, caseIds);
        await sync.testsRan(client, bench.project.id);
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
        setRunning(null);
        return;
      }
    }
    setRunning(null);
    toast.success(tr("Finished comparing {0} models", picked.length));
  };

  const cases = caseIds?.length ? bench.project.cases.filter((c) => caseIds.includes(c.id)) : bench.project.cases;

  return (
    <Modal wide title={tr("Compare models")} onClose={onClose}>
      <div className="form">
        <fieldset>
          <legend>{tr("Choose models to run with the current prompt")}</legend>
          <div className="flex flex-wrap gap-3">
            {models.map((m) => (
              <label key={m} className="flex items-center gap-2 text-sm">
                <Checkbox checked={picked.includes(m)} disabled={!!running} onCheckedChange={(v) => toggle(m, v === true)} />
                <span>{m.replace(" (simulated)", "")}</span>
              </label>
            ))}
          </div>
        </fieldset>

        <div className="flex items-center gap-3">
          <Button type="button" disabled={picked.length < 2 || !!running} onClick={() => void runMatrix()}>
            {running
              ? tr("Running {0} ({1} of {2})…", running.model.replace(" (simulated)", ""), running.index, running.total)
              : tr("Run on {0} models", picked.length)}
          </Button>
          {picked.length < 2 && <span className="fine">{tr("Select at least 2 models.")}</span>}
        </div>
        {error && <p className="error" role="alert">{error}</p>}

        {matching.length > 0 && (
          <div className="scroll">
            <table className="matrix">
              <thead>
                <tr>
                  <th scope="col">{tr("Test")}</th>
                  {matching.map(([m, v]) => (
                    <th scope="col" key={m}>
                      <span>{m.replaceAll("claude-", "")}</span>
                      <small>v{v.n}</small>
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {cases.map((c) => (
                  <tr key={c.id}>
                    <th scope="row">{c.title}</th>
                    {matching.map(([m, v]) => {
                      const t = v.results[c.id];
                      if (!t) return <td key={m}><span className="cell none">{tr("Not run")}</span></td>;
                      const ok = passed(t);
                      return (
                        <td key={m}>
                          <Link to="/traces/$id" params={{ id: t.id }} className="cell" data-ok={ok}>
                            <Icon name={ok ? "pass" : "fail"} />{ok ? tr("Pass") : tr("Fail")}
                          </Link>
                        </td>
                      );
                    })}
                  </tr>
                ))}
              </tbody>
              <tfoot>
                <tr>
                  <th scope="row">{tr("Passing")}</th>
                  {matching.map(([m, v]) => {
                    const tot = versionTotals(bench, v);
                    return <td key={m}>{tot.ran > 0 ? `${tot.score}/${tot.ran}` : "–"}</td>;
                  })}
                </tr>
                <tr>
                  <th scope="row">{tr("Average time per test")}</th>
                  {matching.map(([m, v]) => <td key={m}>{versionTotals(bench, v).time}</td>)}
                </tr>
                {matching.some(([, v]) => versionTotals(bench, v).cost) && (
                  <tr>
                    <th scope="row">{tr("Total cost")}</th>
                    {matching.map(([m, v]) => <td key={m}>{versionTotals(bench, v).cost || "–"}</td>)}
                  </tr>
                )}
              </tfoot>
            </table>
          </div>
        )}

        <footer>
          <ModalClose variant="outline">{tr("Close")}</ModalClose>
        </footer>
      </div>
    </Modal>
  );
}
