import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RadioGroup } from "@/components/ui/radio-group";
import { api, ms, type Project, type ProjectFile, useConfig } from "../api";
import { download, fileName } from "../csv";
import { tr } from "../i18n";
import { Choice, confirm, Field, Icon, Status } from "../ui";
import type { Draft, Edit } from "./draft";
import { HowToRun } from "./HowToRun";

export function Settings({ draft, savedUrl, external, setExternal, hasAgentKey, edit, children }: {
  draft: Draft; savedUrl?: string; external: boolean; setExternal: (external: boolean) => void; hasAgentKey: boolean; edit: Edit; children: ReactNode;
}) {
  const config = useConfig();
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
            {config?.simulated
              ? tr("The simulated model, which only knows the two examples.")
              : tr("{0}, with the prompt and tools of this project.", config?.model)} {tr("Tools give mock responses, so nothing real happens.")}
          </Choice>
          <Choice value="agent" title={tr("My own agent")}>
            {tr("Each test is sent to its URL. It uses its own tools, so whatever they do is real.")}
          </Choice>
        </RadioGroup>
      </fieldset>
      {!external && !draft.example && <HowToRun />}
      {external && (
        <div className="fields indent">
          <Field label={tr("Agent URL")} required>
            <Input type="url" required pattern="https?://.+" placeholder="https://" value={draft.agentUrl ?? ""} onChange={(e) => edit((d) => ({ ...d, agentUrl: e.target.value }))} />
          </Field>
          <AgentKey id={draft.id} saved={hasAgentKey} />
          <TryAgent id={draft.id} ready={!!savedUrl && savedUrl === draft.agentUrl?.trim()} message={draft.cases[0]?.message} />
          <details>
            <summary>{tr("What your agent receives and answers")}</summary>
            <pre>{CONTRACT}</pre>
            <p className="fine">{tr("Only reply is required. Report the tool calls so the checks can see them. A call with \"error\" counts as failed.")}</p>
          </details>
        </div>
      )}
      {children}
    </>
  );
}

const CONTRACT = `POST ${tr("your URL")}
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

/** Saved apart from the project, because the server never sends it back. */
function AgentKey({ id, saved }: { id: string; saved: boolean }) {
  const [key, setKey] = useState("");
  const client = useQueryClient();
  const save = useMutation({
    mutationFn: (value: string) => api.setAgentKey(id, value),
    onSuccess: async (_, value) => {
      setKey("");
      toast.success(value ? tr("Key saved") : tr("Key removed"));
      await client.invalidateQueries({ queryKey: ["project", id] });
    },
  });
  return (
    <div className="field">
      <Field label={tr("Agent key (optional)")} hint={tr("Sent as a Bearer token so your agent can refuse anyone else. Stored encrypted and never shown again.")}>
        <Input
          type="password"
          autoComplete="off"
          value={key}
          placeholder={saved ? tr("Saved. Write another to replace it") : ""}
          onChange={(e) => setKey(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            e.preventDefault();
            if (key) save.mutate(key);
          }}
        />
      </Field>
      <div className="row">
        <Button type="button" variant="outline" size="sm" disabled={!key || save.isPending} onClick={() => save.mutate(key)}>{tr("Save key")}</Button>
        {saved && <Button type="button" variant="ghost" size="sm" disabled={save.isPending} onClick={() => save.mutate("")}>{tr("Remove key")}</Button>}
      </div>
    </div>
  );
}

/** One message to the agent, to find a wrong URL or key before running every test. */
function TryAgent({ id, ready, message }: { id: string; ready: boolean; message?: string }) {
  const [text, setText] = useState("");
  const send = useMutation({ mutationFn: () => api.tryAgent(id, text.trim() || message || tr("Hello")), meta: { quiet: true } });
  const { data } = send;
  return (
    <div className="field">
      <Field label={tr("Try the connection")} hint={ready ? tr("Sends one message and saves nothing. Its tools run for real.") : tr("Available once the URL is saved.")}>
        <Input value={text} maxLength={4_000} placeholder={message || tr("Hello")} onChange={(e) => setText(e.target.value)} onInput={(e) => e.stopPropagation()} onKeyDown={(e) => {
          if (e.key !== "Enter") return;
          e.preventDefault();
          if (ready && !send.isPending) send.mutate();
        }} />
      </Field>
      <Button type="button" variant="outline" size="sm" className="justify-self-start" disabled={!ready || send.isPending} onClick={() => send.mutate()}>{send.isPending ? tr("Waiting for the answer…") : tr("Send message")}</Button>
      <div role="status">
        {!send.isPending && send.error && <p className="error">{send.error.message}</p>}
        {!send.isPending && data && (
          <div className="tried">
            <p className="row"><Status ok={data.ok}>{data.ok ? tr("It answered") : tr("It failed")}</Status> <span className="fine">{ms(data.durationMs)}</span></p>
            {data.reply && <pre>{data.reply}</pre>}
            <p className="fine">{data.tools.length > 0 ? tr("Tools it reported: {0}", data.tools.join(", ")) : tr("It reported no tool calls.")}</p>
          </div>
        )}
      </div>
    </div>
  );
}

/** Takes the project somewhere else, or makes another one like it. */
export function Carry({ project, dirty }: { project: Project; dirty: boolean }) {
  const client = useQueryClient();
  const navigate = useNavigate();
  const file = ({ name, example, prompt, agentUrl, tools, cases }: Project): ProjectFile => ({
    version: 1, name, example, prompt, agentUrl, tools, cases: cases.map((c) => ({ ...c, traceId: undefined })),
  });
  const duplicate = useMutation({
    mutationFn: () => {
      const name = tr("{0} (copy)", project.name);
      return api.addProject({ name: [...name].length > 100 ? project.name : name, project: file(project) });
    },
    onSuccess: async (p) => {
      await client.invalidateQueries({ queryKey: ["projects"] });
      toast.success(tr("Project created"), { description: p.name });
      await navigate({ to: "/projects/$id", params: { id: p.id } });
    },
  });
  return (
    <div className="danger-zone">
      <div>
        <p><strong>{tr("Export the project")}</strong><span>{tr("A .tracebench.json file with the prompt, tools and tests. The command line runs it, and you can import it here.")}</span></p>
        <Button type="button" variant="outline" disabled={dirty} onClick={() => download(fileName(project.name, "tracebench.json"), "application/json", `${JSON.stringify(file(project), null, 2)}\n`)}><Icon name="download" /> {tr("Export")}</Button>
      </div>
      <div>
        <p><strong>{tr("Duplicate the project")}</strong><span>{tr("Another one with the same prompt, tools and tests, without its results or its agent's key.")}</span></p>
        <Button type="button" variant="outline" disabled={dirty || duplicate.isPending} onClick={() => duplicate.mutate()}><Icon name="copy" /> {tr("Duplicate")}</Button>
      </div>
    </div>
  );
}

/** Reset and delete. Neither waits for the form to be saved. */
export function DangerZone({ name, example, filePath, resetting, deleting, onReset, onDelete }: {
  name: string; example: boolean; filePath?: string; resetting: boolean; deleting: boolean; onReset: () => void; onDelete: () => void;
}) {
  return (
    <div className="danger-zone">
      {example && (
        <div>
          <p><strong>{tr("Reset the example")}</strong><span>{tr("Puts it back as it was. Your changes and runs in it are deleted.")}</span></p>
          <Button type="button" variant="outline" disabled={resetting} onClick={async () => {
            if (await confirm({ title: tr("Reset the example"), text: tr("Put the example back as it was? Your changes, versions and runs in this project will be deleted."), action: tr("Reset"), danger: true })) onReset();
          }}>{resetting ? tr("Resetting…") : tr("Reset")}</Button>
        </div>
      )}
      <div>
        <p><strong>{tr("Delete the project")}</strong><span>{filePath ? tr("Deletes {0} from disk along with its versions and runs.", filePath) : tr("Its tests, versions and runs go too.")}</span></p>
        <Button type="button" variant="outline" className="text-bad" disabled={deleting} onClick={async () => {
          const text = filePath
            ? tr("Delete {0} and remove {1} from disk? This can't be undone.", name, filePath)
            : tr("Delete {0} with all its versions and runs? This can't be undone.", name);
          if (await confirm({ title: tr("Delete the project"), text, action: tr("Delete"), danger: true })) onDelete();
        }}>{tr("Delete")}</Button>
      </div>
    </div>
  );
}
