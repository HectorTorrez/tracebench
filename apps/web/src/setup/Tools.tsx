import { memo, useMemo, useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import type { Param, Response } from "../api";
import { tr, useLang } from "../i18n";
import { Empty, Field, Hint, Picker } from "../ui";
import { Conditions } from "./CheckEditor";
import { at, type Edit, editTool, freeName, keyed, newTool, removeParam, renameParam, renameTool, type ToolDraft, without } from "./draft";
import { Check, CODE, Item, NameInput, Subhead } from "./fields";

const types = () => [
  { value: "string", label: tr("Text") },
  { value: "number", label: tr("Number") },
  { value: "integer", label: tr("Whole number") },
  { value: "boolean", label: tr("True or false") },
  { value: "object", label: tr("JSON object") },
  { value: "array", label: tr("JSON list") },
];

/** `external` is a project whose agent runs its own tools, so it needs no responses. */
export function Tools({ tools, external, edit, onRemove }: { tools: ToolDraft[]; external: boolean; edit: Edit; onRemove: (key: string) => void }) {
  const [added, setAdded] = useState("");
  const json = JSON.stringify(tools.map((t) => t.name));
  const names = useMemo(() => JSON.parse(json) as string[], [json]);
  return (
    <>
      <div className="section-head">
        <Button data-add type="button" onClick={() => {
          const t = newTool(freeName(tr("new_tool"), names));
          setAdded(t.key);
          edit((d) => ({ ...d, tools: [...d.tools, t] }));
        }}>{tr("Add tool")}</Button>
        {external && <p>{tr("List only the tools your checks mention, with the same names and parameters.")}</p>}
      </div>
      {tools.length === 0 && <Empty title={tr("No tools yet")}>{external
        ? tr("Add a tool to check that your agent calls it, or that it doesn't.")
        : tr("Add the tools your agent can call, such as looking up an order.")}</Empty>}
      <div className="items" hidden={tools.length === 0}>
        {tools.map((t) => <ToolItem key={t.key} t={t} names={names} external={external} isNew={t.key === added} edit={edit} onRemove={onRemove} />)}
      </div>
    </>
  );
}

const ToolItem = memo(function ToolItem({ t, names, external, isNew, edit, onRemove }: {
  t: ToolDraft; names: string[]; external: boolean; isNew: boolean; edit: Edit; onRemove: (key: string) => void;
}) {
  useLang();
  const setTool = (change: Partial<ToolDraft>) => edit((d) => editTool(d, t.key, change));
  return (
    <Item startOpen={isNew || t.description === ""} summary={<><code>{t.name}</code> <span>{t.description}</span>{t.effect && <em>{tr("Changes something")}</em>}</>}>
      <div className="fields">
        <Field label={tr("Name")} required>
          <NameInput autoFocus={isNew} value={t.name} taken={names.filter((n) => n !== t.name)} onCommit={(name) => edit((d) => renameTool(d, t.key, name))} />
        </Field>
        <Field label={external ? tr("Description (optional)") : tr("Description")} required={!external} hint={external ? undefined : tr("The model reads this to decide when to use the tool.")}>
          <Textarea required={!external} value={t.description} onChange={(e) => setTool({ description: e.target.value })} />
        </Field>
        <div className="field-label">
          <Check label={tr("Changes something, such as a payment or a booking")} checked={t.effect} onChange={(effect) => setTool({ effect })} />
          <Hint>{tr("Each run lists the calls that changed something.")}</Hint>
        </div>

        <Subhead>{tr("Parameters")}</Subhead>
        {t.params.map((p, j) => {
          const set = (change: Partial<Param>) => setTool({ params: at(t.params, j, change) });
          return (
            <div className="param" key={p.key}>
              <Field label={tr("Name")} required>
                <NameInput value={p.name} taken={t.params.filter((o) => o !== p).map((o) => o.name)} onCommit={(name) => edit((d) => renameParam(d, t.key, j, name))} />
              </Field>
              <Field label={tr("Type")}>
                <Picker value={p.type} onChange={(v) => set({ type: v as Param["type"] })} options={types()} />
              </Field>
              <Field label={tr("Description")}><Input value={p.description} onChange={(e) => set({ description: e.target.value })} /></Field>
              <Check label={tr("Required")} checked={p.required} onChange={(required) => set({ required })} />
              <Button type="button" variant="ghost" size="sm" aria-label={tr("Remove parameter {0}", p.name)} onClick={() => edit((d) => removeParam(d, t.key, j))}>{tr("Remove")}</Button>
            </div>
          );
        })}
        <Button type="button" variant="outline" size="sm" className="justify-self-start" onClick={() => setTool({
          params: [...t.params, keyed<Param>({ name: freeName("param", t.params.map((p) => p.name)), type: "string", description: "", required: true })],
        })}>{tr("Add parameter")}</Button>

        {!external && <Responses t={t} set={(responses) => setTool({ responses })} />}
        <Button type="button" variant="ghost" size="sm" className="justify-self-start text-bad" onClick={() => onRemove(t.key)}>{tr("Remove this tool")}</Button>
      </div>
    </Item>
  );
});

function Responses({ t, set }: { t: ToolDraft; set: (responses: ToolDraft["responses"]) => void }) {
  const params = t.params.map((p) => p.name);
  return (
    <>
      <div className="heading">
        <Subhead>{tr("Mock responses")}</Subhead>
        <Hint>{tr("The first match from the top wins. A blank condition matches anything.")}</Hint>
      </div>
      {t.responses.map((r, j) => {
        const change = (to: Partial<Response>) => set(at(t.responses, j, to));
        return (
          <div className="response" key={r.key} role="group" aria-label={tr("Response {0}", j + 1)}>
            <Conditions params={params} values={r.when} onChange={(when) => change({ when })} />
            <Field label={tr("Answer")}><Textarea className={CODE} spellCheck={false} value={r.result} onChange={(e) => change({ result: e.target.value })} /></Field>
            <div className="row">
              <Check label={tr("Answer with an error")} checked={r.error} onChange={(error) => change({ error })} />
              {j > 0 && <Button type="button" variant="ghost" size="sm" onClick={() => {
                const next = [...t.responses];
                [next[j - 1], next[j]] = [next[j]!, next[j - 1]!];
                set(next);
              }}>{tr("Move up")}</Button>}
              {t.responses.length > 1 && <Button type="button" variant="ghost" size="sm" onClick={() => set(without(t.responses, j))}>{tr("Remove")}</Button>}
            </div>
          </div>
        );
      })}
      <Button type="button" variant="outline" size="sm" className="justify-self-start" onClick={() => set([keyed<Response>({ when: {}, result: "", error: false }), ...t.responses])}>
        {tr("Add response at the top")}
      </Button>
    </>
  );
}
