import { Link } from "@tanstack/react-router";
import { memo, useMemo, useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import type { CheckDef } from "../api";
import { plural, tr } from "../i18n";
import { Empty, Field } from "../ui";
import { CheckEditor } from "./CheckEditor";
import { at, type CaseDraft, type Edit, editCase, keyed, newCase, type ToolDraft, type ToolNames, toolNames, without } from "./draft";
import { Item, Subhead } from "./fields";

export function Tests({ cases, tools, edit, onRemove }: { cases: CaseDraft[]; tools: ToolDraft[]; edit: Edit; onRemove: (id: string) => void }) {
  // Only a new name matters to the checks, not every letter of a tool's description.
  const json = JSON.stringify(toolNames(tools));
  const names = useMemo(() => JSON.parse(json) as ToolNames, [json]);
  const [added, setAdded] = useState("");

  return (
    <>
      <div className="section-head">
        <p>{tr("Each test sends one message to the agent. It passes when all of its checks do.")}</p>
        <Button asChild variant="outline"><Link to="/traces">{tr("Create from a trace")}</Link></Button>
      </div>
      {cases.length === 0 && <Empty title={tr("No tests yet")}>{tr("Write the first one below, or start from a run that failed in Traces.")}</Empty>}
      {cases.map((c) => <CaseItem key={c.id} c={c} tools={names} isNew={c.id === added} edit={edit} onRemove={onRemove} />)}
      <Button data-add type="button" variant="outline" size="sm" className="justify-self-start" onClick={() => {
        const c = newCase();
        setAdded(c.id);
        edit((d) => ({ ...d, cases: [...d.cases, c] }));
      }}>{tr("Add test")}</Button>
    </>
  );
}

/** Memoized: typing in one test must not draw the other forty. */
const CaseItem = memo(function CaseItem({ c, tools, isNew, edit, onRemove }: {
  c: CaseDraft; tools: ToolNames; isNew: boolean; edit: Edit; onRemove: (id: string) => void;
}) {
  const set = (change: Partial<CaseDraft>) => edit((d) => editCase(d, c.id, change));
  return (
    <Item startOpen={c.title === ""} summary={<><strong>{c.title || tr("New test")}</strong> <span>{c.expect || c.message}</span> <em>{plural(c.checks.length, "check")}</em></>}>
      <div className="fields">
        <Field label={tr("Test name")} required><Input required autoFocus={isNew} maxLength={100} value={c.title} onChange={(e) => set({ title: e.target.value })} /></Field>
        <Field label={tr("Message to the agent")} required><Textarea required value={c.message} onChange={(e) => set({ message: e.target.value })} /></Field>
        <Field label={tr("What a good answer looks like (optional)")} hint={tr("A note for you. The agent never sees it.")}>
          <Input value={c.expect} onChange={(e) => set({ expect: e.target.value })} />
        </Field>
        <Subhead>{tr("Checks")}</Subhead>
        {c.checks.length === 0 && <p className="error">{tr("Add at least one check, so this test can pass or fail.")}</p>}
        {c.checks.map((k, j) => (
          <CheckEditor
            key={k.key}
            check={k}
            tools={tools}
            onChange={(change) => set({ checks: at(c.checks, j, change) })}
            onRemove={() => set({ checks: without(c.checks, j) })}
          />
        ))}
        <Button type="button" variant="outline" size="sm" className="justify-self-start" onClick={() => set({ checks: [...c.checks, keyed<CheckDef>({ kind: "replies" })] })}>{tr("Add check")}</Button>
        <Button type="button" variant="ghost" size="sm" className="justify-self-start text-bad" onClick={() => onRemove(c.id)}>{tr("Remove this test")}</Button>
      </div>
    </Item>
  );
});
