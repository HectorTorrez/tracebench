import { Link, useNavigate } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RadioGroup } from "@/components/ui/radio-group";
import { adviseError } from "../advice";
import { ApiError, type CheckDef, ms, type Project, type ProjectFile } from "../api";
import { download, fileName } from "../csv";
import { useComputer, useConfig } from "../data/account";
import { useAddProject, useSaveAgentKey, useTryAgent } from "../data/projects";
import { Fixes } from "../Fixes";
import { fromServer, tr } from "../i18n";
import { Choice, confirm, Copy, Field, Status } from "../ui";
import { CheckEditor } from "./CheckEditor";
import { type Draft, type Edit, toolNames } from "./draft";
import { HowToRun } from "./HowToRun";
import { AgentWithPlan } from "./PlanGuide";

const isLoopback = (raw: string) => /^https?:\/\/(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(\/|$)/i.test(raw);

export function Settings({ draft, savedUrl, external, setExternal, hasAgentKey, showErrors = false, edit, children }: {
  draft: Draft; savedUrl?: string; external: boolean; setExternal: (external: boolean) => void; hasAgentKey: boolean; showErrors?: boolean; edit: Edit; children: ReactNode;
}) {
  const accounts = !!useConfig()?.accounts;
  const { data: computer } = useComputer();
  const [keyOpen, setKeyOpen] = useState(hasAgentKey);
  const trimmedUrl = draft.agentUrl?.trim() ?? "";
  const localUrl = isLoopback(trimmedUrl);
  const urlReady = !!savedUrl && savedUrl === trimmedUrl;
  const httpInHosted = accounts && /^http:\/\//i.test(trimmedUrl) && !localUrl;
  const urlError = httpInHosted
    ? tr("This server requires a public https:// address or a localhost address (via your connected computer).")
    : showErrors && !trimmedUrl
      ? tr("Enter the URL where your agent listens.")
      : showErrors && !(accounts ? /^https:\/\/.+/i.test(trimmedUrl) || localUrl : /^https?:\/\/.+/i.test(trimmedUrl))
        ? accounts ? tr("Enter a valid https:// or localhost address.") : tr("Enter a valid http:// or https:// address.")
        : undefined;
  const nameError = showErrors && !draft.name.trim() ? tr("Enter a project name.") : undefined;
  const urlField = (
    <Field
      label={tr("Agent URL")}
      required
      error={urlError}
      hint={accounts
        ? tr("Use http://localhost:4710 if your computer is connected, or paste a public https:// address.")
        : tr("For the example agent, use http://localhost:4710.")}
    >
      <Input
        type="url"
        required
        pattern="https?://.+"
        placeholder={accounts && !computer?.connected ? "https://… or http://localhost:4710" : "http://localhost:4710"}
        value={draft.agentUrl ?? ""}
        onChange={(e) => edit((d) => ({ ...d, agentUrl: e.target.value }))}
      />
    </Field>
  );

  return (
    <>
      <Field label={tr("Project name")} required error={nameError}><Input required maxLength={100} value={draft.name} onChange={(e) => edit((d) => ({ ...d, name: e.target.value }))} /></Field>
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
        <div className="grid gap-5">
          <ol className="steps">
            {accounts ? (
              <>
                <li>
                  <p><strong>{tr("Connect your computer or use a public https address")}</strong></p>
                  <p className="fine">
                    {computer?.connected
                      ? tr("Your computer ({0}) is connected: you can point directly to http://localhost:4710 without opening a tunnel, and your agent automatically receives your subscription model.", computer.name || tr("your computer"))
                      : <>{tr("If your agent runs on your computer, connect it in")} <Link to="/account" className="underline">{tr("Account")}</Link> {tr("and use http://localhost:4710 — no tunnel needed. If it is already deployed, paste its public https URL below.")}</>}
                  </p>
                  {urlField}
                </li>
                {!localUrl && (
                  <li>
                    <p><strong>{tr("Create a key and start your agent")}</strong></p>
                    <AgentKey id={draft.id} saved={hasAgentKey} ready={urlReady} accounts />
                  </li>
                )}
              </>
            ) : (
              <>
                <li>
                  <p><strong>{tr("Start your agent in a terminal and leave it open")}</strong></p>
                  <p className="fine">{tr("To try the example agent, run this from the TraceBench folder:")}</p>
                  <Copy text="node examples/pizzeria-agent/agent.mjs" />
                </li>
                <li>
                  <p><strong>{tr("Paste the address where your agent listens")}</strong></p>
                  {urlField}
                </li>
              </>
            )}
            <li>
              <p><strong>{tr("Test the connection")}</strong></p>
              <TryAgent id={draft.id} ready={urlReady} message={draft.cases[0]?.message} accounts={accounts} />
            </li>
          </ol>
          {!accounts && (
            <details open={keyOpen} onToggle={(e) => setKeyOpen(e.currentTarget.open)}>
              <summary>{tr("Agent key (optional — not needed on localhost)")}</summary>
              <div className="pt-3">
                <AgentKey id={draft.id} saved={hasAgentKey} ready={urlReady} accounts={false} />
              </div>
            </details>
          )}
          <details>
            <summary>{tr("What your agent receives and answers")}</summary>
            <pre>{contract()}</pre>
            <p className="fine">{tr("Only reply is required. Report the tool calls so the checks can see them. A call with \"error\" counts as failed.")}</p>
          </details>
          <AgentWithPlan />
        </div>
      )}
      <Field
        label={tr("Judge model (optional)")}
        hint={tr("Overrides the model used for LLM-as-a-judge checks (for example: claude-haiku-5-5, openai/gpt-4o-mini, openrouter/..., or google/gemini-2.5-flash). Leave empty to use the run model or JUDGE_MODEL.")}
      >
        <Input maxLength={120} value={draft.judgeModel ?? ""} placeholder={tr("Same as run model")} onChange={(e) => edit((d) => ({ ...d, judgeModel: e.target.value }))} />
      </Field>
      <details open={!!draft.monitor?.checks?.length || !!draft.monitor?.webhookUrl}>
        <summary>{tr("Production trace monitoring (online evals)")}</summary>
        <div className="fields pt-3">
          <p className="fine">{tr("Automatically score incoming OTLP traces with checks and optionally send a JSON webhook alert when any check fails.")}</p>
          <Field label={tr("OTLP service name (optional)")} hint={tr("Matches service.name on incoming traces. Leave blank to monitor all incoming traces.")}>
            <Input
              maxLength={120}
              value={draft.monitor?.service ?? ""}
              placeholder="checkout-agent"
              onChange={(e) => edit((d) => ({ ...d, monitor: { ...d.monitor, service: e.target.value } }))}
            />
          </Field>
          <Field label={tr("Alert webhook URL (optional)")} hint={tr("Receives a POST JSON payload whenever a monitored trace fails a check.")}>
            <Input
              type="url"
              value={draft.monitor?.webhookUrl ?? ""}
              placeholder="https://hooks.slack.com/services/…"
              onChange={(e) => edit((d) => ({ ...d, monitor: { ...d.monitor, webhookUrl: e.target.value } }))}
            />
          </Field>
          <div className="grid gap-2">
            <p className="fine"><strong>{tr("Online checks")}</strong></p>
            {(draft.monitor?.checks ?? []).map((check, i) => (
              <CheckEditor
                key={i}
                check={check}
                tools={toolNames(draft.tools)}
                onChange={(change) => edit((d) => {
                  const list = [...(d.monitor?.checks ?? [])];
                  list[i] = { ...list[i]!, ...change };
                  return { ...d, monitor: { ...d.monitor, checks: list } };
                })}
                onRemove={() => edit((d) => ({
                  ...d,
                  monitor: { ...d.monitor, checks: (d.monitor?.checks ?? []).filter((_, j) => j !== i) },
                }))}
              />
            ))}
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="justify-self-start"
              onClick={() => edit((d) => ({
                ...d,
                monitor: { ...d.monitor, checks: [...(d.monitor?.checks ?? []), { kind: "replies" } as CheckDef] },
              }))}
            >
              {tr("Add check")}
            </Button>
          </div>
        </div>
      </details>
      {children}
    </>
  );
}

const contract = () => `POST ${tr("your URL")}
Authorization: Bearer <${tr("the key, if you saved one")}>
X-Tracebench-Model-Url: <${tr("OpenAI-compatible /v1 endpoint, if a model is connected")}>
X-Tracebench-Model-Token: <${tr("temporary token for this run")}>
X-Tracebench-Model: <${tr("model name")}>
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

function AgentKey({ id, saved, ready, accounts }: { id: string; saved: boolean; ready: boolean; accounts: boolean }) {
  const [key, setKey] = useState("");
  const [created, setCreated] = useState("");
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
      <p className="fine">
        {accounts
          ? tr("Create one so that nobody else can use your agent, which has a public address. It isn't your Claude or OpenAI key.")
          : tr("If your agent runs on this computer, leave it empty. If it has a public address, create one so that nobody else can use it. It isn't your Claude or OpenAI key.")}
      </p>
      <div className="row">
        <Button type="button" variant="outline" size="sm" disabled={!ready || save.isPending} onClick={create}>{saved ? tr("Create a new key") : tr("Create a key")}</Button>
        {saved && <Status ok>{tr("Key saved")}</Status>}
        {saved && <Button type="button" variant="ghost" size="sm" disabled={save.isPending} onClick={() => save.mutate("")}>{tr("Remove key")}</Button>}
      </div>
      {!ready && <p className="fine">{tr("Available once the Agent URL is saved.")}</p>}
      {created && saved && (
        <div role="status" className="callout grid gap-2">
          <p><strong>{tr("Saved in TraceBench — you don't need to paste it here.")}</strong> {tr("Copy it now: it won't be shown again.")}</p>
          <p className="fine">{tr("To start the example agent, run this in another terminal from the TraceBench folder and leave it open:")}</p>
          <Copy text={`AGENT_KEY="${created}" node examples/pizzeria-agent/agent.mjs`} />
          <p className="fine">{tr("With your own agent, pass this key as AGENT_KEY and refuse requests without Authorization: Bearer and the key:")}</p>
          <Copy text={created} />
        </div>
      )}
      {saved && !created && (
        <p className="fine">{tr("If you change the Agent URL, this key is removed for security and you'll need to create another one.")}</p>
      )}
      <details>
        <summary>{tr("My agent already has a key")}</summary>
        <div className="grid gap-2 pt-2">
          <Field label={tr("Existing agent key")}>
            <Input
              type="password"
              autoComplete="off"
              value={key}
              placeholder={saved ? tr("Saved. Write another to replace it") : tr("Paste your agent's key")}
              onChange={(e) => setKey(e.target.value)}
              onKeyDown={(e) => {
                if (e.key !== "Enter") return;
                e.preventDefault();
                if (key && ready) save.mutate(key);
              }}
            />
          </Field>
          <div className="row">
            <Button type="button" variant="outline" size="sm" disabled={!key || !ready || save.isPending} onClick={() => save.mutate(key)}>{tr("Save key")}</Button>
          </div>
        </div>
      </details>
    </div>
  );
}

function TryAgent({ id, ready, message, accounts }: { id: string; ready: boolean; message?: string; accounts: boolean }) {
  const [text, setText] = useState("");
  const send = useTryAgent(id);
  const reason = send.error instanceof ApiError ? send.error.reason : send.data && !send.data.ok ? send.data.reply : "";
  const { data } = send;
  const go = () => send.mutate(text.trim() || message || tr("Hello"));
  return (
    <div className="field">
      <Field
        label={tr("Try the connection")}
        hint={accounts
          ? tr("With your agent running (and the tunnel open, if you used one), send one message. Saves nothing; its tools run for real.")
          : tr("With your agent running, send one message. Saves nothing; its tools run for real.")}
      >
        <Input value={text} maxLength={4_000} placeholder={message || tr("Hello")} onChange={(e) => setText(e.target.value)} onInput={(e) => e.stopPropagation()} onKeyDown={(e) => {
          if (e.key !== "Enter") return;
          e.preventDefault();
          if (ready && !send.isPending) go();
        }} />
      </Field>
      <Button type="button" variant="outline" size="sm" className="justify-self-start" disabled={!ready || send.isPending} onClick={go}>{send.isPending ? tr("Waiting for the answer…") : tr("Send message")}</Button>
      {!ready && <p className="fine">{tr("Available once the Agent URL is saved.")}</p>}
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
  const file = ({ name, example, prompt, agentUrl, judgeModel, tools, cases }: Project): ProjectFile => ({
    version: 1, name, example, prompt, agentUrl, ...(judgeModel ? { judgeModel } : {}), tools, cases: cases.map((c) => ({ ...c, traceId: undefined })),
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
