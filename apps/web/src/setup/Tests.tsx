import { Link } from "@tanstack/react-router";
import { memo, useCallback, useMemo, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import type { ChatMessage, CheckDef } from "../api";
import { plural, tr, useLang } from "../i18n";
import { matches } from "../text";
import { Empty, Field, Icon, Picker } from "../ui";
import { CheckEditor } from "./CheckEditor";
import { addSuggested, at, type CaseDraft, copyCase, type Edit, editCase, keyed, newCase, type ToolDraft, type ToolNames, toolNames, without } from "./draft";
import { Item, Subhead } from "./fields";
import { ImportTests } from "./ImportTests";
import { SuggestTests } from "./SuggestTests";

const LIMIT = 500;
const MANY = 8;

export function Tests({ projectId, cases, tools, external, saved, edit, onRemove }: {
  projectId: string; cases: CaseDraft[]; tools: ToolDraft[]; external: boolean; saved: boolean; edit: Edit; onRemove: (id: string) => void;
}) {
  const json = JSON.stringify(toolNames(tools));
  const names = useMemo(() => JSON.parse(json) as ToolNames, [json]);
  const [added, setAdded] = useState("");
  const [importing, setImporting] = useState(false);
  const [suggesting, setSuggesting] = useState(false);
  const [search, setSearch] = useState("");
  const wanted = search.trim();
  const shown = new Set(cases.filter((c) => c.id === added || matches(`${c.title} ${c.message} ${c.expect} ${(c.tags ?? []).join(" ")}`, wanted)).map((c) => c.id));
  const copy = useCallback((c: CaseDraft) => {
    const title = tr("{0} (copy)", c.title);
    const fresh = { ...c, id: newCase().id, title: [...title].length > 100 ? c.title : title, traceId: undefined, checks: c.checks.map((k) => keyed<CheckDef>(k)) };
    setAdded(fresh.id);
    edit((d) => copyCase(d, c.id, fresh));
  }, [edit]);

  return (
    <>
      <div className="section-head">
        {cases.length >= MANY && (
          <Input
            type="search"
            aria-label={tr("Search tests")}
            placeholder={tr("Search tests")}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            onKeyDown={(e) => e.key === "Enter" && e.preventDefault()}
          />
        )}
        <Button data-add type="button" disabled={cases.length >= LIMIT} onClick={() => {
          const c = newCase();
          setAdded(c.id);
          edit((d) => ({ ...d, cases: [...d.cases, c] }));
        }}>{tr("Add test")}</Button>
        <Button type="button" variant="outline" disabled={cases.length >= LIMIT} onClick={() => setSuggesting(true)}><Icon name="suggest" /> {tr("Suggest tests")}</Button>
        <Button type="button" variant="outline" disabled={cases.length >= LIMIT} onClick={() => setImporting(true)}><Icon name="upload" /> {tr("Import tests")}</Button>
        <Button asChild variant="outline"><Link to="/traces">{tr("Create from a trace")}</Link></Button>
      </div>
      {cases.length === 0 && <Empty title={tr("No tests yet")}>{tr("A test is a message to your agent and what should happen. With at least one, you can compare versions of the prompt.")}</Empty>}
      <div className="items" hidden={cases.length === 0} onInvalidCapture={() => setSearch("")}>
        {cases.map((c) => (
          <div key={c.id} hidden={!shown.has(c.id)}>
            <CaseItem c={c} tools={names} isNew={c.id === added} edit={edit} onRemove={onRemove} onCopy={copy} />
          </div>
        ))}
      </div>
      {wanted !== "" && shown.size === 0 && <p className="notice" role="status">{tr("Nothing matches that search.")}</p>}
      {importing && <ImportTests room={LIMIT - cases.length} onClose={() => setImporting(false)} onImport={(more) => {
        edit((d) => ({ ...d, cases: [...d.cases, ...more] }));
        toast.success(tr("{0} added", plural(more.length, "test")));
      }} />}
      {suggesting && <SuggestTests projectId={projectId} tools={tools} external={external} saved={saved} onClose={() => setSuggesting(false)} onAdd={(list) => {
        edit((d) => addSuggested(d, list));
        toast.success(tr("{0} added", plural(list.length, "test")));
      }} />}
    </>
  );
}

const roles = () => [
  { value: "user", label: tr("User") },
  { value: "assistant", label: tr("Assistant") },
];

const CaseItem = memo(function CaseItem({ c, tools, isNew, edit, onRemove, onCopy }: {
  c: CaseDraft; tools: ToolNames; isNew: boolean; edit: Edit; onRemove: (id: string) => void; onCopy: (c: CaseDraft) => void;
}) {
  useLang();
  const set = (change: Partial<CaseDraft>) => edit((d) => editCase(d, c.id, change));
  const history = c.history ?? [];
  const setHistory = (next: ChatMessage[]) => set({ history: next.length > 0 ? next : undefined });
  return (
    <Item startOpen={isNew || c.title === ""} summary={<><strong>{c.title || tr("New test")}</strong> <span>{c.expect || c.message}</span>{!!c.tags?.length && <span className="ml-2 text-xs opacity-70">{c.tags.map((t) => `#${t}`).join(" ")}</span>}</>}>
      <div className="fields">
        <Field label={tr("Test name")} required><Input required autoFocus={isNew} maxLength={100} value={c.title} onChange={(e) => set({ title: e.target.value })} /></Field>
        {history.length > 0 && (
          <div className="history-turns">
            <Subhead>{tr("Earlier messages")}</Subhead>
            {history.map((turn, idx) => (
              <div className="history-turn" key={idx}>
                <div className="row">
                  <Picker
                    className="w-auto"
                    aria-label={tr("Who wrote it")}
                    value={turn.role}
                    onChange={(v) => setHistory(at(history, idx, { role: v as ChatMessage["role"] }))}
                    options={roles()}
                  />
                  <Button type="button" variant="ghost" size="sm" onClick={() => setHistory(without(history, idx))}>{tr("Remove")}</Button>
                </div>
                <Textarea required value={turn.content} onChange={(e) => setHistory(at(history, idx, { content: e.target.value }))} />
              </div>
            ))}
          </div>
        )}
        <Button type="button" variant="outline" size="sm" className="justify-self-start" onClick={() => {
          const nextRole: ChatMessage["role"] = history.at(-1)?.role === "user" ? "assistant" : "user";
          setHistory([...history, { role: nextRole, content: "" }]);
        }}>{tr("Add an earlier message")}</Button>
        <Field label={tr("Message to the agent")} required><Textarea required value={c.message} onChange={(e) => set({ message: e.target.value })} /></Field>
        <Field label={tr("What a good answer looks like (optional)")} hint={tr("A note for you. The agent never sees it.")}>
          <Input value={c.expect} onChange={(e) => set({ expect: e.target.value })} />
        </Field>
        <Field label={tr("Tags (optional)")} hint={tr("Comma-separated labels such as smoke, billing, safety.")}>
          <Input
            value={(c.tags ?? []).join(", ")}
            placeholder="smoke, billing"
            onChange={(e) => {
              const tags = e.target.value.split(",").map((s) => s.trim().toLowerCase()).filter(Boolean);
              set({ tags: tags.length > 0 ? tags : undefined });
            }}
          />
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
        <div className="row">
          <Button type="button" variant="ghost" size="sm" onClick={() => onCopy(c)}><Icon name="copy" /> {tr("Duplicate this test")}</Button>
          <Button type="button" variant="ghost" size="sm" className="text-bad" onClick={() => onRemove(c.id)}>{tr("Remove this test")}</Button>
        </div>
      </div>
    </Item>
  );
});
