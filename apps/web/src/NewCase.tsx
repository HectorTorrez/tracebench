import { useRouter } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import type { CaseDraft, CheckDef, Tool } from "./api";
import { useProject, useProjects } from "./data/projects";
import { useAddCase, useCaseDraft } from "./data/traces";
import { LoadError } from "./QueryState";
import { CheckEditor } from "./setup/CheckEditor";
import { type Keyed, keyed, toolNames } from "./setup/draft";
import { HowToRun } from "./setup/HowToRun";
import { Field, Modal, Picker } from "./ui";
import { tr, fromServer, plural } from "./i18n";

/** Turns a received trace into a test of a project. */
export function NewCase({ traceId, onClose }: { traceId: string; onClose: () => void }) {
  const draft = useCaseDraft(traceId);
  return (
    <Modal title={tr("Create a test from this run")} onClose={onClose}>
      {draft.error && !draft.data ? <p className="error p-6" role="alert">{draft.error.message}</p>
        : !draft.data ? <p className="fine p-6">{tr("Reading the trace…")}</p>
        : <Form traceId={traceId} draft={draft.data} onClose={onClose} />}
    </Modal>
  );
}

function Form({ traceId, draft, onClose }: { traceId: string; draft: CaseDraft; onClose: () => void }) {
  const router = useRouter();
  const shown = useRef(false);
  useEffect(() => {
    shown.current = true;
    return () => {
      shown.current = false;
    };
  }, []);
  const projects = useProjects();
  const [projectId, setProjectId] = useState("");
  const [name, setName] = useState("");
  const [title, setTitle] = useState(draft.title);
  const [message, setMessage] = useState(draft.message);
  const [expect, setExpect] = useState("");
  const [checks, setChecks] = useState<Keyed<CheckDef>[]>(() => [keyed<CheckDef>({ kind: "replies" })]);
  const target = useProject(projectId);
  const own = projectId === "" ? [] : target.data?.project.tools ?? [];
  const added = draft.tools.filter((t) => !own.some((o) => o.name === t.name));
  const tools: Tool[] = [...own, ...added];
  const external = !!projectId && !!target.data?.project.agentUrl;

  const pick = (id: string) => {
    setProjectId(id);
    // Checks may use a tool that only the other project has.
    setChecks((list) => list.filter((k) => !k.tool || draft.tools.some((t) => t.name === k.tool)));
  };
  const create = useAddCase(traceId, {
    onSuccess: async (p) => {
      const see = () => router.navigate({ to: "/projects/$id", params: { id: p.id } });
      // Someone who closed this meanwhile stays where they are.
      const here = shown.current;
      toast.success(tr("Test created"), { description: title, action: here ? undefined : { label: tr("Open project"), onClick: () => void see() } });
      if (here) await see();
    },
  });

  return (
    <form className="form" onSubmit={(e) => {
      e.preventDefault();
      create.mutate({ projectId, name, case: { id: "", title, history: draft.history, message, expect, checks } });
    }}>
      {draft.notes.map((n) => <p className="callout" key={n}>{fromServer(n)}</p>)}
      <Field label={tr("Project")}>
        <Picker
          value={projectId || "new"}
          onChange={(v) => pick(v === "new" ? "" : v)}
          options={[{ value: "new", label: tr("A new project") }, ...(projects.data ?? []).map((p) => ({ value: p.id, label: p.name }))]}
        />
      </Field>
      <LoadError title={tr("Couldn't open your projects")} query={projects} />
      {projectId !== "" && <LoadError title={tr("Couldn't open this project")} query={target} />}
      {projectId === "" && (
        <Field label={tr("Project name")} required><Input required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} /></Field>
      )}
      {(projectId === "" || (target.data && !target.data.project.example && !target.data.project.agentUrl)) && (
        <HowToRun><p><strong>{tr("Nothing can run this test yet.")}</strong> {tr("You can create it now.")}</p></HowToRun>
      )}
      <Field label={tr("Test name")} required><Input required maxLength={100} value={title} onChange={(e) => setTitle(e.target.value)} /></Field>
      {!!draft.history?.length && (
        <p className="fine">{tr("Includes {0} prior conversation turns from the trace.", draft.history.length)}</p>
      )}
      <Field label={tr("Message to the agent")} required><Textarea required value={message} onChange={(e) => setMessage(e.target.value)} /></Field>
      <Field label={tr("What a good answer looks like (optional)")}><Input value={expect} onChange={(e) => setExpect(e.target.value)} /></Field>
      <fieldset>
      <legend>{tr("What should have happened?")}</legend>
      <p className="fine">{tr("The test passes when all of these are true.")}</p>
      {checks.length === 0 && <p className="error">{tr("Add at least one check, so this test can pass or fail.")}</p>}
      {checks.map((k) => (
        <CheckEditor
          key={k.key}
          check={k}
          tools={toolNames(tools)}
          onChange={(change) => setChecks((list) => list.map((c) => (c.key === k.key ? { ...c, ...change } : c)))}
          onRemove={() => setChecks((list) => list.filter((c) => c.key !== k.key))}
        />
      ))}
      <Button type="button" variant="outline" size="sm" className="justify-self-start" onClick={() => setChecks([...checks, keyed<CheckDef>({ kind: "replies" })])}>{tr("Add check")}</Button>
      </fieldset>
      {draft.tools.length > 0 && (
        <p className="fine">
          {added.length > 0 && tr("Adds {0} to the project: {1}.", plural(added.length, "tool"), added.map((t) => t.name).join(", "))}{" "}
          {!external && tr("The answers in the trace become mock responses.")}
          {own.length > 0 && ` ${tr("Changing the project's tools marks its earlier results as outdated.")}`}
        </p>
      )}
      <footer>
        <Button type="button" variant="outline" onClick={onClose}>{tr("Cancel")}</Button>
        <Button type="submit" disabled={create.isPending || checks.length === 0 || (projectId !== "" && !target.data)}>{create.isPending ? tr("Creating…") : tr("Create test")}</Button>
      </footer>
    </form>
  );
}
