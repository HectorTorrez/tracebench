import { useNavigate } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RadioGroup } from "@/components/ui/radio-group";
import { adviseError } from "../advice";
import { ApiError, ms, type Project, type ProjectFile } from "../api";
import { download, fileName } from "../csv";
import { useConfig } from "../data/account";
import { useAddProject, useSaveAgentKey, useTryAgent } from "../data/projects";
import { Fixes } from "../Fixes";
import { fromServer, tr } from "../i18n";
import { Choice, confirm, Copy, Field, Status } from "../ui";
import type { Draft, Edit } from "./draft";
import { HowToRun } from "./HowToRun";
import { AgentWithPlan } from "./PlanGuide";

export function Settings({ draft, savedUrl, external, setExternal, hasAgentKey, edit, children }: {
  draft: Draft; savedUrl?: string; external: boolean; setExternal: (external: boolean) => void; hasAgentKey: boolean; edit: Edit; children: ReactNode;
}) {
  return (
    <>
      <Field label={tr("Project name")} required><Input required maxLength={100} value={draft.name} onChange={(e) => edit((d) => ({ ...d, name: e.target.value }))} /></Field>
      <fieldset>
        <legend>{tr("What runs the tests?")}</legend>
        <RadioGroup value={external ? "agent" : "model"} onValueChange={(v) => {
          setExternal(v === "agent");
          if (v === "model") edit((d) => ({ ...d, agentUrl: "" }));
        }}>
          <Choice value="model" title={tr("A model")}>
            {tr("Tools give mock responses, so nothing real happens.")}
          </Choice>
          <Choice value="agent" title={tr("My own agent")}>
            {tr("Each test is sent to its URL. Its own tools run for real.")}
          </Choice>
        </RadioGroup>
      </fieldset>
      {!external && !draft.example && <HowToRun />}
      {external && (
        <div className="grid gap-4">
          <AgentWithPlan />
          <Field label={tr("Agent URL")} required hint={tr("The address where your agent listens. It has to be running, in a terminal or on a server.")}>
            <Input type="url" required pattern="https?://.+" placeholder="https://" value={draft.agentUrl ?? ""} onChange={(e) => edit((d) => ({ ...d, agentUrl: e.target.value }))} />
          </Field>
          <AgentKey id={draft.id} saved={hasAgentKey} ready={!!savedUrl && savedUrl === draft.agentUrl?.trim()} />
          <TryAgent id={draft.id} ready={!!savedUrl && savedUrl === draft.agentUrl?.trim()} message={draft.cases[0]?.message} />
          <details>
            <summary>{tr("What your agent receives and answers")}</summary>
            <pre>{contract()}</pre>
            <p className="fine">{tr("Only reply is required. Report the tool calls so the checks can see them. A call with \"error\" counts as failed.")}</p>
          </details>
        </div>
      )}
      {children}
    </>
  );
}

const contract = () => `POST ${tr("your URL")}
Authorization: Bearer <${tr("the key, if you saved one")}>
{"message": "Will it rain in Lima?", "prompt": "…"}

200 OK
{
  "reply": "Probably not.",
  "toolCalls": [
    {"name": "get_forecast", "args": {"city": "Lima"}, "result": {"rain": 5}, "durationMs": 120}
  ],
  "model": "…", "tokensIn": 120, "tokensOut": 18, "costUsd": 0.0004
}`;

const newAgentKey = () => Array.from(crypto.getRandomValues(new Uint8Array(24)), (byte) => byte.toString(16).padStart(2, "0")).join("");

function AgentKey({ id, saved, ready }: { id: string; saved: boolean; ready: boolean }) {
  const [key, setKey] = useState("");
  const [created, setCreated] = useState("");
  const accounts = useConfig()?.accounts;
  const save = useSaveAgentKey(id, {
    onSuccess: (_, value) => {
      setKey("");
      setCreated("");
      toast.success(value ? tr("Key saved") : tr("Key removed"));
    },
  });
  const create = async () => {
    if (saved && !(await confirm({ title: tr("Create a new key"), text: tr("The saved key stops working. Start your agent again with the new one."), action: tr("Create a new key") }))) return;
    const value = newAgentKey();
    save.mutate(value, { onSuccess: () => setCreated(value) });
  };
  return (
    <div className="field">
      <Field label={tr("Agent key (optional)")} hint={accounts
        ? tr("Create one so that nobody else can use your agent, which has a public address. It isn't your Claude or OpenAI key.")
        : tr("If your agent runs on this computer, leave it empty. If it has a public address, create one so that nobody else can use it. It isn't your Claude or OpenAI key.")}>
        <Input
          type="password"
          autoComplete="off"
          value={key}
          placeholder={saved ? tr("Saved. Write another to replace it") : tr("Paste it here only if your agent already has one")}
          onChange={(e) => setKey(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            e.preventDefault();
            if (key) save.mutate(key);
          }}
        />
      </Field>
      <div className="row">
        <Button type="button" variant="outline" size="sm" disabled={!ready || save.isPending} onClick={create}>{saved ? tr("Create a new key") : tr("Create a key")}</Button>
        <Button type="button" variant="outline" size="sm" disabled={!key || save.isPending} onClick={() => save.mutate(key)}>{tr("Save key")}</Button>
        {saved && <Button type="button" variant="ghost" size="sm" disabled={save.isPending} onClick={() => save.mutate("")}>{tr("Remove key")}</Button>}
      </div>
      {!ready && <p className="fine">{tr("Available once the URL is saved.")}</p>}
      {created && saved && (
        <div role="status" className="grid gap-2">
          <p>{tr("The key is already saved here. Start the example agent with this command, from the TraceBench folder. Copy it now: it won't be shown again.")}</p>
          <Copy text={`AGENT_KEY="${created}" node examples/pizzeria-agent/agent.mjs`} />
          <p className="fine">{tr("With another agent, set that AGENT_KEY where it runs, and make it refuse requests without the header Authorization: Bearer and the key.")}</p>
        </div>
      )}
    </div>
  );
}

function TryAgent({ id, ready, message }: { id: string; ready: boolean; message?: string }) {
  const [text, setText] = useState("");
  const send = useTryAgent(id);
  const accounts = useConfig()?.accounts;
  const reason = send.error instanceof ApiError ? send.error.reason : send.data && !send.data.ok ? send.data.reply : "";
  const { data } = send;
  const go = () => send.mutate(text.trim() || message || tr("Hello"));
  return (
    <div className="field">
      <Field label={tr("Try the connection")} hint={tr("Sends one message and saves nothing. Its tools run for real.")}>
        <Input value={text} maxLength={4_000} placeholder={message || tr("Hello")} onChange={(e) => setText(e.target.value)} onInput={(e) => e.stopPropagation()} onKeyDown={(e) => {
          if (e.key !== "Enter") return;
          e.preventDefault();
          if (ready && !send.isPending) go();
        }} />
      </Field>
      <Button type="button" variant="outline" size="sm" className="justify-self-start" disabled={!ready || send.isPending} onClick={go}>{send.isPending ? tr("Waiting for the answer…") : tr("Send message")}</Button>
      {!ready && <p className="fine">{tr("Available once the URL is saved.")}</p>}
      <div role="status">
        {!send.isPending && send.error && <p className="error">{send.error.message}</p>}
        {!send.isPending && data && (
          <div className="tried">
            <p className="row"><Status ok={data.ok}>{data.ok ? tr("It answered") : tr("It failed")}</Status> <span className="fine">{ms(data.durationMs)}</span></p>
            {data.reply && <pre>{data.ok ? data.reply : fromServer(data.reply)}</pre>}
            <p className="fine">{data.tools.length > 0 ? tr("Tools it reported: {0}", data.tools.join(", ")) : tr("It reported no tool calls.")}</p>
          </div>
        )}
      </div>
      {!send.isPending && reason && <Fixes list={adviseError(reason, accounts)} />}
    </div>
  );
}

export function Carry({ project, dirty }: { project: Project; dirty: boolean }) {
  const navigate = useNavigate();
  const file = ({ name, example, prompt, agentUrl, tools, cases }: Project): ProjectFile => ({
    version: 1, name, example, prompt, agentUrl, tools, cases: cases.map((c) => ({ ...c, traceId: undefined })),
  });
  const duplicate = useAddProject({
    onSuccess: async (p) => {
      toast.success(tr("Project created"), { description: p.name });
      await navigate({ to: "/projects/$id", params: { id: p.id } });
    },
  });
  return (
    <>
      <Button type="button" variant="outline" disabled={dirty} onClick={() => download(fileName(project.name, "tracebench.json"), "application/json", `${JSON.stringify(file(project), null, 2)}\n`)}>{tr("Export the project")}</Button>
      <Button type="button" variant="outline" disabled={dirty || duplicate.isPending} onClick={() => {
        const name = tr("{0} (copy)", project.name);
        duplicate.mutate({ name: [...name].length > 100 ? project.name : name, project: file(project) });
      }}>{tr("Duplicate the project")}</Button>
    </>
  );
}

export function DangerZone({ name, example, filePath, resetting, deleting, onReset, onDelete }: {
  name: string; example: boolean; filePath?: string; resetting: boolean; deleting: boolean; onReset: () => void; onDelete: () => void;
}) {
  return (
    <>
      {example && (
        <Button type="button" variant="outline" disabled={resetting} onClick={async () => {
          if (await confirm({ title: tr("Reset the example"), text: tr("Put the example back as it was? Your changes, versions and runs in this project will be deleted."), action: tr("Reset"), danger: true })) onReset();
        }}>{resetting ? tr("Resetting…") : tr("Reset the example")}</Button>
      )}
      <Button type="button" variant="ghost" className="text-bad" disabled={deleting} onClick={async () => {
        const text = filePath
          ? tr("Delete {0} and remove {1} from disk? This can't be undone.", name, filePath)
          : tr("Delete {0} with all its versions and runs? This can't be undone.", name);
        if (await confirm({ title: tr("Delete the project"), text, action: tr("Delete"), danger: true })) onDelete();
      }}>{tr("Delete the project")}</Button>
    </>
  );
}
