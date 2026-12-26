import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import type { CheckDef, CheckKind } from "../api";
import { tr } from "../i18n";
import { Picker } from "../ui";
import type { ToolNames } from "./draft";

const kinds = (): Record<CheckKind, string> => ({
  called: tr("Calls a tool"),
  called_once: tr("Calls a tool exactly once"),
  not_called: tr("Never calls a tool"),
  called_before: tr("Calls a tool before another"),
  replies: tr("Replies"),
  reply_contains: tr("The reply mentions"),
  reply_excludes: tr("The reply never mentions"),
  reply_matches: tr("The reply matches a regular expression"),
  max_steps: tr("Maximum steps"),
  max_latency_ms: tr("Maximum time (ms)"),
  max_cost_usd: tr("Maximum cost (USD)"),
  judge: tr("A model grades the reply"),
});
const usesTool = (kind: CheckKind) => kind === "called" || kind === "called_once" || kind === "not_called" || kind === "called_before";
const usesLimit = (kind: CheckKind) => kind === "max_steps" || kind === "max_latency_ms" || kind === "max_cost_usd";

/** A check in one line, to read and not to edit. */
export function checkText({ kind, tool, before, args, text, max }: CheckDef) {
  const values = Object.entries(args ?? {}).map(([k, v]) => `${k}=${v}`).join(", ");
  const what = tool ? `${tool}${values && ` (${values})`}${before ? ` → ${before}` : ""}` : text || max;
  return what ? `${kinds()[kind]}: ${what}` : kinds()[kind];
}

export function CheckEditor({ check, tools, onChange, onRemove }: {
  check: CheckDef;
  tools: ToolNames;
  onChange: (change: Partial<CheckDef>) => void;
  onRemove: () => void;
}) {
  const tool = tools.find((t) => t.name === check.tool);
  const withTool = usesTool(check.kind);
  const needsTwoTools = check.kind === "called_before";
  const withLimit = usesLimit(check.kind);
  const defaultMax = (kind: CheckKind) => (kind === "max_steps" ? 5 : kind === "max_latency_ms" ? 5000 : 0.05);
  return (
    <div className="check" role="group" aria-label={kinds()[check.kind]}>
      <div className="row">
        <Picker aria-label={tr("Check")} value={check.kind} onChange={(v) => {
          const kind = v as CheckKind;
          if (kind === "called_before") {
            const first = check.tool || tools[0]?.name;
            const second = tools.find((t) => t.name !== first)?.name ?? tools[1]?.name ?? "";
            onChange({ kind, tool: first, before: second, args: check.args ?? {}, text: undefined, max: undefined });
          } else if (usesTool(kind)) {
            onChange({ kind, tool: check.tool || tools[0]?.name, before: undefined, args: check.args ?? {}, text: undefined, max: undefined });
          } else if (usesLimit(kind)) {
            onChange({ kind, tool: undefined, before: undefined, args: undefined, text: undefined, max: check.max && check.max > 0 ? check.max : defaultMax(kind) });
          } else {
            onChange({ kind, tool: undefined, before: undefined, args: undefined, max: undefined });
          }
        }} options={Object.entries(kinds()).map(([value, label]) => ({
          value,
          label,
          disabled: (value === "called_before" && tools.length < 2) || (tools.length === 0 && usesTool(value as CheckKind)),
        }))} />
        {withTool && (
          <Picker aria-label={tr("Tool")} value={check.tool ?? ""} onChange={(t) => onChange({ tool: t, args: {} })} options={tools.map((t) => ({ value: t.name, label: t.name }))} />
        )}
        {needsTwoTools && (
          <>
            <span className="fine">{tr("before")}</span>
            <Picker
              aria-label={tr("Second tool")}
              value={check.before ?? ""}
              onChange={(before) => onChange({ before })}
              options={tools.filter((t) => t.name !== check.tool).map((t) => ({ value: t.name, label: t.name }))}
            />
          </>
        )}
        {(check.kind === "reply_contains" || check.kind === "reply_excludes" || check.kind === "reply_matches") && (
          <Input
            aria-label={check.kind === "reply_matches" ? tr("Regular expression") : tr("Text")}
            placeholder={check.kind === "reply_matches" ? "^\\$?\\d+" : undefined}
            required
            value={check.text ?? ""}
            onChange={(e) => onChange({ text: e.target.value })}
          />
        )}
        {withLimit && (
          <Input
            type="number"
            aria-label={tr("Limit")}
            required
            min={check.kind === "max_cost_usd" ? "0.0001" : "1"}
            step={check.kind === "max_cost_usd" ? "0.001" : "1"}
            className="w-28"
            value={check.max ?? ""}
            onChange={(e) => onChange({ max: e.target.value === "" ? undefined : Number(e.target.value) })}
          />
        )}
        <Button type="button" variant="ghost" size="sm" aria-label={tr("Remove check: {0}", kinds()[check.kind])} onClick={onRemove}>{tr("Remove")}</Button>
      </div>
      {check.kind === "judge" && (
        <Textarea
          aria-label={tr("Grading criteria")}
          required
          placeholder={tr("e.g. Politely declines and cites the 30-day window without inventing policies.")}
          value={check.text ?? ""}
          onChange={(e) => onChange({ text: e.target.value })}
        />
      )}
      {withTool && tool && <Conditions params={tool.params} values={check.args ?? {}} onChange={(args) => onChange({ args })} />}
    </div>
  );
}

/** One optional value per parameter. Blank means any value. */
export function Conditions({ params, values, onChange }: { params: string[]; values: Record<string, string>; onChange: (v: Record<string, string>) => void }) {
  if (params.length === 0) return null;
  return (
    <div className="conditions">
      {params.map((name) => (
        <label key={name}>
          <code>{name}</code>
          <Input placeholder={tr("any")} value={values[name] ?? ""} onChange={(e) => onChange({ ...values, [name]: e.target.value })} />
        </label>
      ))}
    </div>
  );
}
