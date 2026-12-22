import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { CheckDef, CheckKind } from "../api";
import { tr } from "../i18n";
import { Picker } from "../ui";
import type { ToolNames } from "./draft";

const KINDS: Record<CheckKind, string> = {
  called: tr("Calls a tool"),
  called_once: tr("Calls a tool exactly once"),
  not_called: tr("Never calls a tool"),
  replies: tr("Replies"),
  reply_contains: tr("The reply mentions"),
  reply_excludes: tr("The reply never mentions"),
};
const usesTool = (kind: CheckKind) => kind === "called" || kind === "called_once" || kind === "not_called";

export function CheckEditor({ check, tools, onChange, onRemove }: {
  check: CheckDef;
  tools: ToolNames;
  onChange: (change: Partial<CheckDef>) => void;
  onRemove: () => void;
}) {
  const tool = tools.find((t) => t.name === check.tool);
  const withTool = usesTool(check.kind);
  return (
    <div className="check" role="group" aria-label={KINDS[check.kind]}>
      <div className="row">
        <Picker aria-label={tr("Check")} value={check.kind} onChange={(v) => {
          const kind = v as CheckKind;
          onChange(usesTool(kind) ? { kind, tool: check.tool || tools[0]?.name, args: check.args ?? {} } : { kind, tool: undefined, args: undefined });
        }} options={Object.entries(KINDS).map(([value, label]) => ({ value, label, disabled: tools.length === 0 && usesTool(value as CheckKind) }))} />
        {withTool && (
          <Picker aria-label={tr("Tool")} value={check.tool ?? ""} onChange={(tool) => onChange({ tool, args: {} })} options={tools.map((t) => ({ value: t.name, label: t.name }))} />
        )}
        {(check.kind === "reply_contains" || check.kind === "reply_excludes") && (
          <Input aria-label={tr("Text")} required value={check.text ?? ""} onChange={(e) => onChange({ text: e.target.value })} />
        )}
        <Button type="button" variant="ghost" size="sm" aria-label={tr("Remove check: {0}", KINDS[check.kind])} onClick={onRemove}>{tr("Remove")}</Button>
      </div>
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
