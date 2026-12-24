import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { api, traceEnv, useConfig } from "./api";
import { confirm, Field, Page, Picker } from "./ui";
import { tr } from "./i18n";

export function SignIn() {
  const failed = new URLSearchParams(location.search).get("signin") === "failed";
  useEffect(() => {
    if (failed) toast.error(tr("GitHub didn't complete the sign-in. Try again."), { id: "signin", duration: Infinity });
  }, [failed]);
  return (
    <div className="signin">
      <h1>{tr("Find the step where your agent went wrong")}</h1>
      <p>{tr("Replay a run, change the prompt at that point and see which cases it fixes or breaks. Your projects, traces and keys are only yours.")}</p>
      <p><Button asChild size="lg"><a href="/auth/login">{tr("Sign in with GitHub")}</a></Button></p>
      <p className="fine">{tr("TraceBench only reads your public profile.")}</p>
    </div>
  );
}

export function AccountPage() {
  const config = useConfig();
  if (!config?.user) return <h1>{tr("This server has no accounts.")}</h1>;
  return (
    <Page title={tr("Account")} about={tr("Signed in as {0}.", config.user.login)}>
      <div className="setup account">
      <ModelForm saved={config.user.model} models={config.models ?? []} />
      <TraceKey />
      <Leave />
      </div>
    </Page>
  );
}

function ModelForm({ saved, models }: { saved: string; models: string[] }) {
  const client = useQueryClient();
  const [model, setModel] = useState(saved);
  const [key, setKey] = useState("");
  const save = useMutation({
    mutationFn: () => api.setModel(model, key),
    meta: { failed: tr("The model wasn't saved") },
    onSuccess: async () => {
      setKey("");
      toast.success(tr("Model saved"));
      await client.invalidateQueries();
    },
  });
  return (
    <section>
      <h2>{tr("Model")}</h2>
      <p className="fine">{tr("The simulated model is free and knows the two examples. A Claude model runs any project and is billed to your own API key.")}</p>
      <form className="fields plain" onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}>
        <Field label={tr("Model")}>
          <Picker
            value={model || "simulated"}
            onChange={(v) => setModel(v === "simulated" ? "" : v)}
            options={[{ value: "simulated", label: tr("Simulated") }, ...models.map((m) => ({ value: m, label: m }))]}
          />
        </Field>
        {model !== "" && (
          <Field label={tr("Anthropic API key")} required={saved === ""} hint={tr("Stored encrypted and never shown again. Going back to the simulated model deletes it.")}>
            <Input type="password" autoComplete="off" required={saved === ""} value={key} placeholder={saved ? tr("Leave blank to keep the saved one") : ""} onChange={(e) => setKey(e.target.value)} />
          </Field>
        )}
        <Button type="submit" disabled={save.isPending || (model === saved && key === "")}>{save.isPending ? tr("Checking…") : tr("Save model")}</Button>
      </form>
    </section>
  );
}

function TraceKey() {
  const create = useMutation({ mutationFn: api.newTraceKey });
  const env = create.data && traceEnv(create.data.key);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(env ?? "");
      toast.success(tr("Copied"));
    } catch {
      toast.error(tr("Couldn't copy. Select the text instead."));
    }
  };
  return (
    <section>
      <h2>{tr("Trace key")}</h2>
      <p className="fine">{tr("Your agents need it to send traces to your account. A new key replaces the one before.")}</p>
      <div role="status" className="grid justify-items-start gap-3">
        {env && (
          <>
            <pre>{env}</pre>
            <p className="fine">{tr("Copy it now: it won't be shown again.")}</p>
            <Button type="button" size="sm" onClick={() => void copy()}>{tr("Copy")}</Button>
          </>
        )}
      </div>
      <Button type="button" variant="outline" disabled={create.isPending} onClick={async () => {
        if (await confirm({ title: tr("Create a new key"), text: tr("If you already have a trace key, it stops working and the agents that use it can't send traces until you change it there."), action: tr("Create a new key") })) create.mutate();
      }}>{tr("Create a new key")}</Button>
    </section>
  );
}

function Leave() {
  const config = useConfig();
  const done = { onSuccess: () => location.assign("/") };
  const logout = useMutation({ mutationFn: api.logout, ...done });
  const remove = useMutation({ mutationFn: api.deleteAccount, ...done });
  return (
    <section>
      <h2>{tr("Session")}</h2>
      <Button type="button" variant="outline" disabled={logout.isPending} onClick={() => logout.mutate()}>{tr("Sign out")}</Button>
      <Button type="button" variant="ghost" size="sm" className="text-bad" disabled={remove.isPending} onClick={async () => {
        if (await confirm({ title: tr("Delete my account"), text: `${tr("Delete your account with all its projects, traces and keys? This can't be undone.")}${config?.teams?.length ? ` ${tr("You also leave your teams. The ones where you are alone are deleted.")}` : ""}`, action: tr("Delete"), danger: true })) remove.mutate();
      }}>{tr("Delete my account")}</Button>
    </section>
  );
}
