import { Link, useParams, useRouter } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ago, type SharedItem, type Team, traceEnv } from "./api";
import {
  useConfig, useCreateTeam, useDeleteTeam, useInviteToTeam, useJoinTeam, useNewTeamTraceKey, useRemoveMember, useSaveTeamModel, useTeams,
} from "./data/account";
import { useCreateToken, useRevokeShare, useRevokeToken, useShares, useTokens } from "./data/shares";
import { tr } from "./i18n";
import { apiProviderOptions, defaultModelFor, keyLabel, modelPlaceholder, presetsFor, type Provider, providerOf } from "./modelProviders";
import { QueryState } from "./QueryState";
import { Capped, confirm, Copy, Field, Hint, Icon, Page, Picker } from "./ui";

const roleName = (role: "owner" | "member") => (role === "owner" ? tr("Owner") : tr("Member"));

export function TeamPage() {
  const config = useConfig();
  return (
    <Page title={config?.accounts ? tr("Team & CI") : tr("CI & Sharing")}>
      <div className="setup account">
        {config?.accounts && config.user && <TeamsSection />}
        <TokensSection />
        <SharesSection />
      </div>
    </Page>
  );
}

function TeamsSection() {
  const config = useConfig();
  const teamsQuery = useTeams();
  const [name, setName] = useState("");
  const [inviteUrl, setInviteUrl] = useState<{ teamId: string; url: string }>();

  const create = useCreateTeam({
    onSuccess: (t) => {
      setName("");
      toast.success(tr("Team created"), { description: t.name });
    },
  });
  const invite = useInviteToTeam({
    onSuccess: (res, teamId) => {
      const full = `${location.origin}${res.url}`;
      setInviteUrl({ teamId, url: full });
      navigator.clipboard?.writeText(full).then(() => toast.success(tr("Invite link copied")), () => {});
    },
  });
  const removeMember = useRemoveMember({ onSuccess: () => toast.success(tr("Member removed")) });
  const deleteTeam = useDeleteTeam({ onSuccess: () => toast.success(tr("Team deleted")) });

  return (
    <section>
      <h2>{tr("Teams")}</h2>
      <form className="row" onSubmit={(e) => {
        e.preventDefault();
        if (name.trim()) create.mutate(name);
      }}>
        <Input
          aria-label={tr("New team name")}
          placeholder={tr("New team name")}
          required
          maxLength={80}
          className="flex-1 min-w-0"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <Button type="submit" variant="outline" disabled={create.isPending || !name.trim()}>{create.isPending ? tr("Creating…") : tr("Create team")}</Button>
      </form>

      <QueryState
        query={{ ...teamsQuery, data: teamsQuery.data?.teams }}
        loading={tr("Loading teams…")}
        failed={tr("Couldn't open your teams")}
        empty={<p className="fine">{tr("Create a team to share projects, traces and a model with other people.")}</p>}
      >{(teams) => (
        <div className="team-list">
          {teams.map((t: Team) => (
            <div key={t.id} className="team-card">
              <div className="row">
                <strong>{t.name}</strong>
                {t.role === "owner" && (
                  <Button type="button" size="sm" variant="outline" className="ml-auto" disabled={invite.isPending} onClick={() => invite.mutate(t.id)}>
                    {tr("Copy invite link")}
                  </Button>
                )}
              </div>

              {inviteUrl?.teamId === t.id && (
                <div>
                  <p className="fine mb-1">{tr("This link works for 7 days.")}</p>
                  <Copy text={inviteUrl.url} />
                </div>
              )}

              {!!t.members?.length && (
                <ul className="team-members">
                  {t.members.map((m) => (
                    <li key={m.userId} className="row">
                      <span>@{m.login}</span>
                      <span className="fine">{roleName(m.role)}</span>
                      {t.role === "owner" && m.login === config?.user?.login ? (
                        <Button type="button" size="xs" variant="ghost" className="ml-auto text-bad" disabled={deleteTeam.isPending} onClick={async () => {
                          if (await confirm({
                            title: tr("Delete team"),
                            text: tr("Delete {0} with all its shared projects, traces and tokens? This can't be undone.", t.name),
                            action: tr("Delete"),
                            danger: true,
                          })) deleteTeam.mutate(t.id);
                        }}>{tr("Delete team")}</Button>
                      ) : (t.role === "owner" || m.login === config?.user?.login) && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          className="ml-auto text-bad"
                          disabled={removeMember.isPending}
                          onClick={async () => {
                            if (await confirm({
                              title: tr("Remove member"),
                              text: tr("Remove @{0} from {1}?", m.login, t.name),
                              action: tr("Remove"),
                              danger: true,
                            })) removeMember.mutate({ teamId: t.id, userId: m.userId, self: m.login === config?.user?.login });
                          }}
                        >
                          {m.login === config?.user?.login ? tr("Leave") : tr("Remove")}
                        </Button>
                      )}
                    </li>
                  ))}
                </ul>
              )}

              {t.role === "owner" && (
                <TeamOwnerControls team={t} models={config?.models ?? []} />
              )}
            </div>
          ))}
        </div>
      )}</QueryState>
    </section>
  );
}

function TeamOwnerControls({ team, models }: { team: Team; models: string[] }) {
  const saved = team.model ?? "";
  const savedBaseUrl = team.baseUrl ?? "";
  const [provider, setProvider] = useState<Provider>(() => providerOf(saved, savedBaseUrl));
  const [model, setModel] = useState(saved);
  const [key, setKey] = useState("");
  const [baseUrl, setBaseUrl] = useState(savedBaseUrl);
  const saveModel = useSaveTeamModel(team.id, {
    onSuccess: () => {
      setKey("");
      toast.success(tr("Model saved"));
    },
  });
  const traceKey = useNewTeamTraceKey(team.id);

  const pickProvider = (next: Provider) => {
    setProvider(next);
    setKey("");
    if (next !== "custom") setBaseUrl("");
    setModel(defaultModelFor(next, models, model));
  };

  const presetList = presetsFor(provider, models);
  const needsKey = provider !== "simulated";
  const sameProvider = provider === providerOf(saved, savedBaseUrl);
  const hasKey = sameProvider && saved !== "";
  const dirty = model !== saved || key !== "" || baseUrl.trim() !== savedBaseUrl;

  return (
    <details>
      <summary>{tr("Model and trace key")}</summary>
      <div className="fields mt-3">
        <form className="fields plain" onSubmit={(e) => {
          e.preventDefault();
          saveModel.mutate({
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
                ...apiProviderOptions(),
              ]}
            />
          </Field>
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
              <Input required value={model} onChange={(e) => setModel(e.target.value)} placeholder={modelPlaceholder(provider)} />
            </Field>
          )}
          {provider === "custom" && (
            <Field label={tr("Base URL")} required hint={tr("OpenAI-compatible /v1 endpoint, for example https://api.example.com/v1.")}>
              <Input type="url" required value={baseUrl} placeholder="https://…/v1" onChange={(e) => setBaseUrl(e.target.value)} />
            </Field>
          )}
          {needsKey && (
            <Field label={keyLabel(provider)} required={!hasKey && provider !== "custom"}>
              <Input type="password" autoComplete="off" required={!hasKey && provider !== "custom"} value={key} placeholder={hasKey ? tr("Leave blank to keep the saved one") : ""} onChange={(e) => setKey(e.target.value)} />
            </Field>
          )}
          <Button type="submit" size="sm" disabled={saveModel.isPending || !dirty}>{saveModel.isPending ? tr("Checking…") : tr("Save model")}</Button>
        </form>

        <div className="grid justify-items-start gap-2">
          <Button type="button" size="sm" variant="outline" disabled={traceKey.isPending} onClick={() => traceKey.mutate()}>
            {tr("Create a new key")}
          </Button>
          {traceKey.data && <Copy text={traceEnv(traceKey.data.key)} />}
        </div>
      </div>
    </details>
  );
}

function TokensSection() {
  const config = useConfig();
  const tokens = useTokens();
  const [name, setName] = useState("");
  const [createdSecret, setCreatedSecret] = useState("");

  const create = useCreateToken({
    onSuccess: (res) => {
      setName("");
      setCreatedSecret(res.secret);
      toast.success(tr("CI token created"));
    },
  });
  const revoke = useRevokeToken({ onSuccess: () => toast.success(tr("Token revoked")) });

  const ciSnippet = `TRACEBENCH_TOKEN=${createdSecret || "<your-token>"} \\
tracebench test --publish ${location.origin} --share --pr-comment report.md`;

  return (
    <section>
      <div className="heading">
        <h2>{tr("CI tokens")}</h2>
        {config?.activeTeam && <Hint>{tr("Tokens created here publish CI runs into team {0}.", config.activeTeam.name)}</Hint>}
      </div>

      <form className="row" onSubmit={(e) => {
        e.preventDefault();
        if (name.trim()) create.mutate(name);
      }}>
        <Input
          aria-label={tr("Token name")}
          placeholder={tr("Token name")}
          required
          maxLength={80}
          className="flex-1 min-w-0"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <Button type="submit" variant="outline" disabled={create.isPending || !name.trim()}>{create.isPending ? tr("Creating…") : tr("Create token")}</Button>
      </form>

      {createdSecret && (
        <div className="grid gap-2">
          <p className="fine">{tr("Copy it now: it won't be shown again.")}</p>
          <Copy text={createdSecret} />
        </div>
      )}

      <QueryState query={tokens} loading={tr("Loading tokens…")} failed={tr("Couldn't open the tokens")} empty={<p className="fine">{tr("With a token, GitHub Actions can publish test runs here and comment on pull requests.")}</p>}>{(list) => (
        <ul className="team-members">
          {list.map((t) => (
            <li key={t.id} className="row">
              <strong>{t.name}</strong>
              <span className="fine">{ago(t.createdAt)}</span>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                className="ml-auto text-bad"
                disabled={revoke.isPending}
                onClick={async () => {
                  if (await confirm({ title: tr("Revoke token"), text: tr("Revoke {0}? Whatever publishes with it stops working.", t.name), action: tr("Revoke"), danger: true })) revoke.mutate(t.id);
                }}
              >{tr("Revoke")}</Button>
            </li>
          ))}
        </ul>
      )}</QueryState>

      <details>
        <summary>{tr("How to publish from GitHub Actions")}</summary>
        <div className="mt-2">
          <Copy text={ciSnippet} />
        </div>
      </details>
    </section>
  );
}

function SharesSection() {
  const shares = useShares();
  const revoke = useRevokeShare({ onSuccess: () => toast.success(tr("Link revoked")) });
  const copy = (token: string) => {
    const url = `${location.origin}/share/${token}`;
    navigator.clipboard?.writeText(url).then(() => toast.success(tr("Share link copied"), { description: url }), () => toast(url));
  };
  const nameOf = (s: SharedItem) => (s.version ? `${s.name} v${s.version}` : s.name || tr("Unnamed run"));
  return (
    <section>
      <div className="heading">
        <h2>{tr("Shared links")}</h2>
        <Hint>{tr("Anyone with one of these links can see that run or report, without an account.")}</Hint>
      </div>
      <QueryState
        query={shares}
        loading={tr("Loading links…")}
        failed={tr("Couldn't open the shared links")}
        empty={<p className="fine">{tr("Share a run or a version to give someone a link that opens without an account.")}</p>}
      >{(list) => (
        <ul className="team-members">
          <Capped items={list} limit={20}>{(s) => (
            <li key={s.token} className="row">
              <Link to="/share/$token" params={{ token: s.token }} className="flex-1 [overflow-wrap:anywhere]">{nameOf(s)}</Link>
              <span className="fine">{ago(s.createdAt)}</span>
              <Button type="button" size="xs" variant="ghost" aria-label={tr("Copy the link of {0}", nameOf(s))} onClick={() => copy(s.token)}><Icon name="copy" /></Button>
              <Button type="button" size="xs" variant="ghost" className="text-bad" aria-label={tr("Revoke the link of {0}", nameOf(s))} disabled={revoke.isPending} onClick={async () => {
                if (await confirm({ title: tr("Revoke link"), text: tr("Whoever has the link of {0} can't open it anymore.", nameOf(s)), action: tr("Revoke"), danger: true })) revoke.mutate(s.token);
              }}>{tr("Revoke")}</Button>
            </li>
          )}</Capped>
        </ul>
      )}</QueryState>
    </section>
  );
}

export function JoinTeamPage() {
  const { token } = useParams({ from: "/join/$token" });
  const router = useRouter();
  const join = useJoinTeam({
    onSuccess: async (team) => {
      toast.success(tr("Joined {0}", team.name));
      await router.navigate({ to: "/" });
    },
  });

  const joined = useRef("");
  useEffect(() => {
    if (joined.current === token) return;
    joined.current = token;
    join.mutate(token);
  }, [token]);

  return (
    <Page title={tr("Joining team…")}>
      {join.isPending && <p className="notice">{tr("Accepting invite link…")}</p>}
      {join.error && (
        <div className="grid justify-items-start gap-3">
          <p className="error">{join.error.message}</p>
          <Button type="button" variant="outline" onClick={() => void router.navigate({ to: "/" })}>{tr("See all projects")}</Button>
        </div>
      )}
    </Page>
  );
}
