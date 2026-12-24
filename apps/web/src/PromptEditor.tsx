import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { type ReactNode, useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { api, useConfig } from "./api";
import { KEYS, Picker } from "./ui";
import { tr } from "./i18n";

const REPEAT_OPTIONS = [1, 3, 5, 10].map((n) => ({ value: String(n), label: `${n}×` }));

type Props = {
  label?: string;
  example?: string;
  value: string;
  onChange: (text: string) => void;
  onRun: () => void;
  canRun: boolean;
  /** It is running: the text can still be edited, but not run again. */
  busy?: boolean;
  repeats?: number;
  onRepeats?: (n: number) => void;
  model?: string;
  models?: string[];
  onModel?: (m: string) => void;
  error?: ReactNode;
  action: ReactNode;
};

/**
 * A prompt field. With the simulated model it lists the instructions that model understood;
 * a real model reads everything, so only suggestions are left. Only examples have them.
 */
export function PromptEditor({ label = tr("System prompt"), example, value, onChange, onRun, canRun, busy = false, repeats, onRepeats, model, models, onModel, error, action }: Props) {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setSettled(value), 150);
    return () => clearTimeout(t);
  }, [value]);
  const simulated = useConfig()?.simulated ?? true;
  const rules = useQuery({
    queryKey: ["rules", example, settled],
    queryFn: () => api.rules(example ?? "", settled),
    placeholderData: keepPreviousData,
    enabled: !!example,
  });

  return (
    <div className="editor">
      <Label htmlFor="prompt">{label}</Label>
      <Textarea
        id="prompt"
        className="max-h-[420px] min-h-[200px] resize-y font-mono md:text-[13px] md:leading-relaxed"
        value={value}
        maxLength={131072}
        spellCheck={false}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && canRun && !busy) {
            e.preventDefault();
            onRun();
          }
        }}
      />
      {/* It stays focused while it runs, which a disabled button would not. */}
      <div className="run-bar">
        <Button type="button" disabled={!canRun && !busy} aria-disabled={busy || undefined} onClick={() => !busy && onRun()}>
          {action}{canRun && !busy && <kbd>{KEYS.run}</kbd>}
        </Button>
        {onRepeats && (
          <Picker
            className="w-auto"
            aria-label={tr("Times to run each test")}
            disabled={busy}
            value={String(repeats ?? 1)}
            onChange={(v) => onRepeats(Number(v))}
            options={REPEAT_OPTIONS}
          />
        )}
        {onModel && models && models.length > 1 && (
          <Picker
            className="w-auto"
            aria-label={tr("Model to run")}
            disabled={busy}
            value={model || models[0]!}
            onChange={onModel}
            options={models.map((m) => ({ value: m, label: m.replace(" (simulated)", "") }))}
          />
        )}
      </div>
      {error && <p className="error">{error}</p>}
      {!!rules.data?.length && <p className="fine">{simulated ? tr("Instructions the simulated model understands:") : tr("Ideas to add:")}</p>}
      <ul className="rules" aria-label={simulated ? tr("Instructions the simulated model understands") : tr("Suggested instructions")}>
        {rules.data?.filter((r) => simulated || !r.detected).map((r) => (
          <li key={r.id} data-on={r.detected}>
            <span>{r.label}</span>
            {!r.detected && (
              <Button type="button" variant="outline" size="xs" className="ml-auto" aria-label={tr("Add: {0}", r.suggest)} onClick={() => onChange(`${value.trimEnd()}\n${r.suggest}`.trimStart())}>
                {tr("Add")}
              </Button>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}
