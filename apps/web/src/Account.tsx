import { useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { traceEnv } from "./api";
import { useComputer, useConfig, useDeleteAccount, useDisconnectComputer, useLogout, useNewConnectKey, useNewTraceKey, useSaveModel } from "./data/account";
import { confirm, Copy, Field, Hint, Icon, Page, Picker } from "./ui";
import { tr } from "./i18n";
import { type Program, Programs, SignedIn } from "./setup/PlanGuide";

export function AccountPage() {
  const config = useConfig();
  if (!config?.user) return <h1>{tr("This server has no accounts.")}</h1>;
  return (
    <Page title={tr("Account")} about={tr("Signed in as {0}.", config.user.login)}>
      <div className="setup account">
      <ModelForm saved={config.user.model} savedBaseUrl={config.baseUrl ?? ""} models={config.models ?? []} />
      <Plan />
      <TraceKey />
      <Leave />
      </div>
    </Page>
  );
}

const usesPlan = (model: string) => /^(claude-code|codex|antigravity|gemini|ollama|opencode)\//.test(model);
const planLabel = (model: string) => {
  const at = model.indexOf("/");
  const program = model.slice(0, at);
  const name = model.slice(at + 1);
  const source = program === "codex" ? tr("your ChatGPT plan")
    : program === "antigravity" ? tr("your Google plan")
    : program === "gemini" ? tr("Gemini CLI, retired")
    : program === "ollama" ? "Ollama"
    : program === "opencode" ? "OpenCode"
    : tr("your Claude plan");
  return `${name} (${source})`;
};

const OPENAI_PRESETS = ["openai/gpt-4.1", "openai/gpt-4.1-mini", "openai/gpt-4o", "openai/gpt-4o-mini", "openai/o3-mini"];
const OPENROUTER_PRESETS = ["openrouter/anthropic/claude-sonnet-4", "openrouter/openai/gpt-4o", "openrouter/google/gemini-2.5-pro"];
const GOOGLE_PRESETS = ["google/gemini-2.5-flash", "google/gemini-2.5-pro"];

type Provider = "simulated" | "plan" | "anthropic" | "openai" | "openrouter" | "google" | "custom";

function providerOf(model: string, baseUrl: string): Provider {
  if (!model) return "simulated";
  if (usesPlan(model)) return "plan";
  if (baseUrl) return "custom";
  if (model.startsWith("openai/")) return "openai";
  if (model.startsWith("openrouter/")) return "openrouter";
  if (model.startsWith("google/")) return "google";
  return "anthropic";
}

function keyLabel(provider: Provider) {
  switch (provider) {
    case "anthropic": return tr("Anthropic API key");
    case "openai": return tr("OpenAI API key");
    case "openrouter": return tr("OpenRouter API key");
    case "google": return tr("Google Gemini API key");
    default: return tr("API key");
  }
}

function ModelForm({ saved, savedBaseUrl, models }: { saved: string; savedBaseUrl: string; models: string[] }) {
  const [provider, setProvider] = useState<Provider>(() => providerOf(saved, savedBaseUrl));
  const [model, setModel] = useState(saved);
  const [key, setKey] = useState("");
  const [baseUrl, setBaseUrl] = useState(savedBaseUrl);
  const { data: computer } = useComputer();
  const plans = [...new Set([...(computer?.models ?? []), ...[saved, model].filter(usesPlan)])];
  const needsKey = provider !== "simulated" && provider !== "plan";
  const sameProvider = provider === providerOf(saved, savedBaseUrl);
  const hasKey = sameProvider && saved !== "" && !usesPlan(saved);
  const save = useSaveModel({
    onSuccess: () => {
      setKey("");
      toast.success(tr("Model saved"));
    },
  });

  const pickProvider = (next: Provider) => {
    setProvider(next);
    setKey("");
    if (next !== "custom") setBaseUrl("");
    if (next === "simulated") setModel("");
    else if (next === "plan") setModel(plans[0] ?? "");
    else if (next === "anthropic") setModel(models[0] ?? "");
    else if (next === "openai") setModel(OPENAI_PRESETS[0]!);
    else if (next === "openrouter") setModel(OPENROUTER_PRESETS[0]!);
    else if (next === "google") setModel(GOOGLE_PRESETS[0]!);
    else if (next === "custom") setModel(model.startsWith("openai/") ? model : "openai/gpt-4o-mini");
  };

  const presetList = provider === "anthropic" ? models
    : provider === "openai" ? OPENAI_PRESETS
    : provider === "openrouter" ? OPENROUTER_PRESETS
    : provider === "google" ? GOOGLE_PRESETS
    : [];

  const dirty = model !== saved || key !== "" || baseUrl.trim() !== savedBaseUrl;

  return (
    <section>
      <div className="heading">
        <h2>{tr("Model")}</h2>
        <Hint>{tr("The simulated model is free and knows the two examples. Any other runs any project, with a provider on your computer or with your API key.")}</Hint>
      </div>
      <form className="fields plain" onSubmit={(e) => {
        e.preventDefault();
        save.mutate({
          model: provider === "simulated" ? "" : model.trim(),
          key: needsKey ? key : "",
          baseUrl: provider === "custom" ? baseUrl.trim() : "",
        });
      }}>
        <Field label={tr("Provider")}>
          <Picker
            aria-label={tr("Provider")}
            value={provider}
            onChange={(v) => pickProvider(v as Provider)}
            options={[
              { value: "simulated", label: tr("Simulated") },
              ...(plans.length > 0 ? [{ value: "plan", label: tr("Connected computer") }] : []),
              { value: "anthropic", label: "Anthropic (Claude)" },
              { value: "openai", label: "OpenAI" },
              { value: "openrouter", label: "OpenRouter" },
              { value: "google", label: "Google Gemini" },
              { value: "custom", label: tr("Custom OpenAI-compatible") },
            ]}
          />
        </Field>
        {provider === "plan" && (
          <Field label={tr("Model")}>
            <Picker
              aria-label={tr("Model")}
              value={model}
              onChange={setModel}
              options={plans.map((m) => ({ value: m, label: planLabel(m) }))}
            />
          </Field>
        )}
        {presetList.length > 0 && (
          <Field label={tr("Model")}>
            <Picker
              aria-label={tr("Model")}
              value={presetList.includes(model) ? model : "__custom"}
              onChange={(v) => { if (v !== "__custom") setModel(v); }}
              options={[
                ...presetList.map((m) => ({ value: m, label: m })),
                ...(!presetList.includes(model) && model ? [{ value: "__custom", label: model }] : []),
              ]}
            />
          </Field>
        )}
        {(provider === "openai" || provider === "openrouter" || provider === "google" || provider === "custom") && (
          <Field
            label={tr("Model ID")}
            required
            hint={provider === "custom" ? tr("Use the prefix openai/<model-id>.") : tr("You can pick a preset above or type any model ID for this provider.")}
          >
            <Input required value={model} onChange={(e) => setModel(e.target.value)} placeholder={provider === "openrouter" ? "openrouter/anthropic/claude-sonnet-4" : provider === "google" ? "google/gemini-2.5-flash" : "openai/gpt-4.1"} />
          </Field>
        )}
        {provider === "custom" && (
          <Field label={tr("Base URL")} required hint={tr("OpenAI-compatible /v1 endpoint, for example https://api.example.com/v1.")}>
            <Input type="url" required value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} placeholder="https://…/v1" />
          </Field>
        )}
        {usesPlan(model) && computer && !computer.connected && (
          <p className="callout">{tr("Your computer isn't connected, so this model can't run now. Connect it below.")}</p>
        )}
        {needsKey && (
          <Field label={keyLabel(provider)} required={!hasKey && provider !== "custom"} hint={tr("Stored encrypted and never shown again. Changing to the simulated model or to your plan deletes it.")}>
            <Input type="password" autoComplete="off" required={!hasKey && provider !== "custom"} value={key} placeholder={hasKey ? tr("Leave blank to keep the saved one") : ""} onChange={(e) => setKey(e.target.value)} />
          </Field>
        )}
        <Button type="submit" disabled={save.isPending || !dirty}>{save.isPending ? tr("Checking…") : tr("Save model")}</Button>
      </form>
    </section>
  );
}

function Plan() {
  const [program, setProgram] = useState<Program>("claude");
  const { data: computer } = useComputer();
  const create = useNewConnectKey();
  const disconnect = useDisconnectComputer();
  const programs = [
    computer?.models.some((m) => m.startsWith("claude-code/")) && "Claude Code",
    computer?.models.some((m) => m.startsWith("codex/")) && "Codex",
    computer?.models.some((m) => m.startsWith("antigravity/")) && "Antigravity CLI",
    computer?.models.some((m) => m.startsWith("ollama/")) && "Ollama",
    computer?.models.some((m) => m.startsWith("opencode/")) && "OpenCode",
  ].filter(Boolean).join(", ");
  return (
    <section>
      <div className="heading">
        <h2>{tr("Models on your computer")}</h2>
        <Hint>{tr("Use the plans or local models you already have, without an API key. They run on your computer through Claude Code, Codex, Antigravity CLI, Ollama or OpenCode. TraceBench sends them the prompts and never sees your sign-in.")}</Hint>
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
        <>
          <Programs value={program} onChange={setProgram} />
          <ol className="steps">
            <SignedIn program={program} />
            {!create.data ? <li><p>{tr("Press Connect a computer. You get a command and a key to paste in that terminal.")}</p></li> : (
              <>
                <li>
                  <p>{computer?.installer
                    ? tr("Run this in a terminal, on the computer where your provider is ready. It installs the tracebench command and connects it. For macOS and Linux; on Windows, use WSL.")
                    : tr("Run this from the TraceBench folder, on the computer where your provider is ready. It builds the tracebench command and connects it.")}</p>
                  <Copy text={computer?.installer ? `curl -fsSL ${location.origin}/install.sh | sh -s -- ${location.origin}` : `make build && ./bin/tracebench connect ${location.origin}`} />
                </li>
                <li>
                  <p>{tr("When it says “Key from Account”, paste this key. It asks only once. Copy it now: it won't be shown again.")}</p>
                  <Copy text={create.data.key} />
                  <p className="fine">{tr("It isn't an API key: it only links that computer with your account here.")}</p>
                </li>
              </>
            )}
            <li><p>{tr("Leave that terminal open. When this page says Connected, choose a model from your computer above and save it.")}</p></li>
          </ol>
        </>
      )}
      {computer?.connected ? (
        <Button type="button" variant="outline" disabled={disconnect.isPending} onClick={async () => {
          if (await confirm({ title: tr("Disconnect the computer"), text: tr("The runs in progress stop, and you need a new key to connect it again."), action: tr("Disconnect") })) disconnect.mutate(undefined, { onSuccess: () => create.reset() });
        }}>{tr("Disconnect")}</Button>
      ) : !create.data && (
        <>
          <Button type="button" variant="outline" disabled={create.isPending} onClick={() => create.mutate()}>{tr("Connect a computer")}</Button>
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
