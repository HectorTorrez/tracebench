import { useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { traceEnv } from "./api";
import { useComputer, useConfig, useDeleteAccount, useDisconnectComputer, useLogout, useNewConnectKey, useNewTraceKey, useSaveModel } from "./data/account";
import { confirm, Copy, Field, Hint, Icon, Page, Picker } from "./ui";
import { tr } from "./i18n";
import { SignedIn } from "./setup/PlanGuide";

export function AccountPage() {
  const config = useConfig();
  if (!config?.user) return <h1>{tr("This server has no accounts.")}</h1>;
  return (
    <Page title={tr("Account")} about={tr("Signed in as {0}.", config.user.login)}>
      <div className="setup account">
      <ModelForm saved={config.user.model} models={config.models ?? []} />
      <Plan />
      <TraceKey />
      <Leave />
      </div>
    </Page>
  );
}

/** Models that run with the person's plan have the program that runs them in their name. */
const usesPlan = (model: string) => /^(claude-code|codex)\//.test(model);
const planLabel = (model: string) => {
  const [program, name] = model.split("/");
  return `${name} (${program === "codex" ? tr("your ChatGPT plan") : tr("your Claude plan")})`;
};

function ModelForm({ saved, models }: { saved: string; models: string[] }) {
  const [model, setModel] = useState(saved);
  const [key, setKey] = useState("");
  const { data: computer } = useComputer();
  // The saved one stays in the list while the computer is away.
  const plans = [...new Set([...(computer?.models ?? []), ...[saved, model].filter(usesPlan)])];
  const needsKey = model !== "" && !usesPlan(model);
  const hasKey = saved !== "" && !usesPlan(saved);
  const save = useSaveModel({
    onSuccess: () => {
      setKey("");
      toast.success(tr("Model saved"));
    },
  });
  return (
    <section>
      <div className="heading">
        <h2>{tr("Model")}</h2>
        <Hint>{tr("The simulated model is free and knows the two examples. Any other runs any project, with your own Claude or ChatGPT plan or with your API key.")}</Hint>
      </div>
      <form className="fields plain" onSubmit={(e) => {
        e.preventDefault();
        save.mutate({ model, key: needsKey ? key : "" });
      }}>
          <Picker
            aria-label={tr("Model")}
            value={model || "simulated"}
            onChange={(v) => setModel(v === "simulated" ? "" : v)}
            options={[{ value: "simulated", label: tr("Simulated") }, ...plans.map((m) => ({ value: m, label: planLabel(m) })), ...models.map((m) => ({ value: m, label: `${m} (${tr("API key")})` }))]}
          />
        {usesPlan(model) && computer && !computer.connected && (
          <p className="callout">{tr("Your computer isn't connected, so this model can't run now. Connect it below.")}</p>
        )}
        {needsKey && (
          <Field label={tr("Anthropic API key")} required={!hasKey} hint={tr("Stored encrypted and never shown again. Changing to the simulated model or to your plan deletes it.")}>
            <Input type="password" autoComplete="off" required={!hasKey} value={key} placeholder={hasKey ? tr("Leave blank to keep the saved one") : ""} onChange={(e) => setKey(e.target.value)} />
          </Field>
        )}
        <Button type="submit" disabled={save.isPending || (model === saved && key === "")}>{save.isPending ? tr("Checking…") : tr("Save model")}</Button>
      </form>
    </section>
  );
}

function Plan() {
  const { data: computer } = useComputer();
  const create = useNewConnectKey();
  const disconnect = useDisconnectComputer();
  const programs = [
    computer?.models.some((m) => m.startsWith("claude-code/")) && "Claude Code",
    computer?.models.some((m) => m.startsWith("codex/")) && "Codex",
  ].filter(Boolean).join(", ");
  return (
    <section>
      <div className="heading">
        <h2>{tr("Your Claude or ChatGPT plan")}</h2>
        <Hint>{tr("Use the plan you already pay for, without an API key. The models run on your computer, with the Claude Code or Codex you are signed in to. TraceBench sends them the prompts and never sees your sign-in.")}</Hint>
        <span className="status-pill ml-auto" data-on={computer?.connected || undefined}>
          {computer?.connected ? tr("Connected") : tr("Not connected")}
        </span>
      </div>
      <p role="status">
        {computer?.connected
          ? tr("Connected: {0}, with {1}. Choose the model above.", computer.name || tr("your computer"), programs)
          : create.data ? tr("Waiting for your computer…") : tr("No computer is connected.")}
      </p>
      {!computer?.connected && (
        <ol className="steps">
          <SignedIn program="claude" />
          {!create.data ? <li><p>{tr("Press Connect a computer. You get a command and a key to paste in that terminal.")}</p></li> : (
            <>
              <li>
                <p>{computer?.installer
                  ? tr("Run this in a terminal, on the computer where you use Claude Code or Codex. It installs the tracebench command and connects it. For macOS and Linux; on Windows, use WSL.")
                  : tr("Run this from the TraceBench folder, on the computer where you use Claude Code or Codex. It builds the tracebench command and connects it.")}</p>
                <Copy text={computer?.installer ? `curl -fsSL ${location.origin}/install.sh | sh -s -- ${location.origin}` : `make build && ./bin/tracebench connect ${location.origin}`} />
              </li>
              <li>
                <p>{tr("When it says “Key from Account”, paste this key. It asks only once. Copy it now: it won't be shown again.")}</p>
                <Copy text={create.data.key} />
                <p className="fine">{tr("It isn't a Claude or OpenAI key: it only links that computer with your account here.")}</p>
              </li>
            </>
          )}
          <li><p>{tr("Leave that terminal open. When this page says Connected, choose a model of your plan above and save it.")}</p></li>
        </ol>
      )}
      {computer?.connected ? (
        <Button type="button" variant="outline" disabled={disconnect.isPending} onClick={async () => {
          if (await confirm({ title: tr("Disconnect the computer"), text: tr("The runs in progress stop, and you need a new key to connect it again."), action: tr("Disconnect") })) disconnect.mutate(undefined, { onSuccess: () => create.reset() });
        }}>{tr("Disconnect")}</Button>
      ) : !create.data && (
        <>
          <Button type="button" variant="outline" disabled={create.isPending} onClick={() => create.mutate()}>{tr("Connect a computer")}</Button>
          <p className="fine">{tr("With ChatGPT it's the same with Codex: codex login status and codex login.")}</p>
          <p className="fine">{tr("If you connected it before, run tracebench connect there again. Connecting here creates a new key and the one before stops working.")}</p>
        </>
      )}
    </section>
  );
}

function TraceKey() {
  const create = useNewTraceKey();
  return (
    <section>
      <div className="heading">
        <h2>{tr("Trace key")}</h2>
        <Hint>{tr("Your agents need it to send traces to your account. A new key replaces the one before.")}</Hint>
      </div>
      {create.data && (
        <div role="status" className="grid gap-2">
          <p className="fine">{tr("Copy it now: it won't be shown again.")}</p>
          <Copy text={traceEnv(create.data.key)} />
        </div>
      )}
      <Button type="button" variant="outline" disabled={create.isPending} onClick={async () => {
        if (await confirm({ title: tr("Create a new key"), text: tr("If you already have a trace key, it stops working and the agents that use it can't send traces until you change it there."), action: tr("Create a new key") })) create.mutate();
      }}>{tr("Create a new key")}</Button>
    </section>
  );
}

function Leave() {
  const config = useConfig();
  const logout = useLogout();
  const remove = useDeleteAccount();
  return (
    <section className="danger-card">
      <h2>{tr("Session")}</h2>
      <div className="row">
      <Button type="button" variant="outline" disabled={logout.isPending} onClick={() => logout.mutate()}><Icon name="logout" /> {tr("Sign out")}</Button>
      <Button type="button" variant="ghost" size="sm" className="text-bad" disabled={remove.isPending} onClick={async () => {
        if (await confirm({ title: tr("Delete my account"), text: `${tr("Delete your account with all its projects, traces and keys? This can't be undone.")}${config?.teams?.length ? ` ${tr("You also leave your teams. The ones where you are alone are deleted.")}` : ""}`, action: tr("Delete"), danger: true })) remove.mutate();
      }}>{tr("Delete my account")}</Button>
      </div>
    </section>
  );
}
