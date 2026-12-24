import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams, useRouter } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { api, ago, type SharedItem, type Team, traceEnv, useConfig } from "./api";
import { tr } from "./i18n";
import { confirm, Copy, Field, Icon, Page, Picker } from "./ui";

const ROLES = { owner: tr("Owner"), member: tr("Member") };

export function TeamPage() {
  const config = useConfig();
  return (
    <Page
      title={config?.accounts ? tr("Team & CI") : tr("CI & Sharing")}
      about={config?.accounts
        ? tr("Share projects, traces and CI runs with teammates, or generate CI publish tokens.")
        : tr("Generate CI publish tokens to push eval runs and shareable reports from GitHub Actions.")}
    >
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
  const client = useQueryClient();
  const teamsQuery = useQuery({ queryKey: ["teams"], queryFn: api.teams });
  const [name, setName] = useState("");
  const [inviteUrl, setInviteUrl] = useState<{ teamId: string; url: string }>();

  const refreshAll = async () => {
    await client.invalidateQueries();
  };

  const create = useMutation({
    mutationFn: () => api.createTeam(name),
    onSuccess: async (t) => {
      setName("");
      toast.success(tr("Team created"), { description: t.name });
      await refreshAll();
    },
  });

  const switchTo = useMutation({
    mutationFn: (teamId: string) => api.switchTeam(teamId),
    onSuccess: async () => {
      await refreshAll();
      toast.success(tr("Switched workspace"));
    },
  });

  const invite = useMutation({
    mutationFn: (teamId: string) => api.createTeamInvite(teamId),
    onSuccess: (res, teamId) => {
      const full = `${location.origin}${res.url}`;
      setInviteUrl({ teamId, url: full });
      navigator.clipboard?.writeText(full).then(() => toast.success(tr("Invite link copied")), () => {});
    },
  });

  const removeMember = useMutation({
    mutationFn: ({ teamId, userId }: { teamId: string; userId: string }) => api.removeTeamMember(teamId, userId),
    onSuccess: async () => {
      toast.success(tr("Member removed"));
      await refreshAll();
    },
  });

  const deleteTeam = useMutation({
    mutationFn: (teamId: string) => api.deleteTeam(teamId),
    onSuccess: async () => {
      toast.success(tr("Team deleted"));
      await refreshAll();
    },
  });

  const teams = teamsQuery.data?.teams ?? config?.teams ?? [];
  const activeId = teamsQuery.data?.activeTeamId ?? config?.activeTeam?.id ?? "";

  return (
    <section>
      <h2>{tr("Teams")}</h2>
      <p className="fine">{tr("Every team has its own shared projects, traces, CI tokens and model key.")}</p>

      <form className="row" onSubmit={(e) => {
        e.preventDefault();
        if (name.trim()) create.mutate();
      }}>
        <Input
          placeholder={tr("New team name")}
          required
          maxLength={80}
          className="max-w-xs"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <Button type="submit" disabled={create.isPending || !name.trim()}>{create.isPending ? tr("Creating…") : tr("Create team")}</Button>
        {activeId && (
          <Button type="button" variant="outline" disabled={switchTo.isPending} onClick={() => switchTo.mutate("")}>
            {tr("Switch to personal")}
          </Button>
        )}
      </form>

      {teams.length > 0 && (
        <div className="team-list">
          {teams.map((t: Team) => (
            <div key={t.id} className="panel team-card">
              <div className="row">
                <strong>{t.name}</strong>
                <Badge variant="outline">{ROLES[t.role]}</Badge>
                {activeId === t.id && <Badge variant="success">{tr("Active")}</Badge>}
                <div className="row ml-auto">
                  {activeId !== t.id && (
                    <Button type="button" size="sm" variant="outline" disabled={switchTo.isPending} onClick={() => switchTo.mutate(t.id)}>
                      {tr("Open workspace")}
                    </Button>
                  )}
                  {t.role === "owner" && (
                    <Button type="button" size="sm" variant="outline" disabled={invite.isPending} onClick={() => invite.mutate(t.id)}>
                      {tr("Copy invite link")}
                    </Button>
                  )}
                </div>
              </div>

              {inviteUrl?.teamId === t.id && (
                <div>
                  <p className="fine mb-1">{tr("Share this 7-day invite link with teammates:")}</p>
                  <Copy text={inviteUrl.url} />
                </div>
              )}

              {!!t.members?.length && (
                <ul className="team-members">
                  {t.members.map((m) => (
                    <li key={m.userId} className="row">
                      <span>@{m.login}</span>
                      <span className="fine">{ROLES[m.role]}</span>
                      {(t.role === "owner" || m.login === config?.user?.login) && (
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
                            })) removeMember.mutate({ teamId: t.id, userId: m.userId });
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
                <TeamOwnerControls team={t} models={config?.models ?? []} onDelete={() => deleteTeam.mutate(t.id)} deleting={deleteTeam.isPending} />
              )}
            </div>
          ))}
        </div>
      )}
    </section>
  );
}

function TeamOwnerControls({ team, models, onDelete, deleting }: { team: Team; models: string[]; onDelete: () => void; deleting: boolean }) {
  const client = useQueryClient();
  const [model, setModel] = useState(team.model ?? "");
  const [key, setKey] = useState("");
  const saveModel = useMutation({
    mutationFn: () => api.setTeamModel(team.id, model, key),
    onSuccess: async () => {
      setKey("");
      toast.success(tr("Model saved"));
      await client.invalidateQueries();
    },
  });
  const traceKey = useMutation({ mutationFn: () => api.newTeamTraceKey(team.id) });

  return (
    <details className="pt-2 border-t">
      <summary>{tr("Team model, OTLP key & danger zone")}</summary>
      <div className="fields mt-3">
        <form className="fields plain" onSubmit={(e) => {
          e.preventDefault();
          saveModel.mutate();
        }}>
          <Field label={tr("Team model")}>
            <Picker
              value={model || "simulated"}
              onChange={(v) => setModel(v === "simulated" ? "" : v)}
              options={[{ value: "simulated", label: tr("Simulated") }, ...models.map((m) => ({ value: m, label: m }))]}
            />
          </Field>
          {model !== "" && (
            <Field label={tr("Anthropic API key")} required={!team.model}>
              <Input type="password" autoComplete="off" required={!team.model} value={key} placeholder={team.model ? tr("Leave blank to keep the saved one") : ""} onChange={(e) => setKey(e.target.value)} />
            </Field>
          )}
          <Button type="submit" size="sm" disabled={saveModel.isPending || (model === (team.model ?? "") && key === "")}>{tr("Save model")}</Button>
        </form>

        <div className="grid justify-items-start gap-2">
          <Button type="button" size="sm" variant="outline" disabled={traceKey.isPending} onClick={() => traceKey.mutate()}>
            {tr("Create team OTLP trace key")}
          </Button>
          {traceKey.data && <Copy text={traceEnv(traceKey.data.key)} />}
        </div>

        <Button type="button" size="sm" variant="ghost" className="justify-self-start text-bad" disabled={deleting} onClick={async () => {
          if (await confirm({
            title: tr("Delete team"),
            text: tr("Delete {0} with all its shared projects, traces and tokens? This can't be undone.", team.name),
            action: tr("Delete"),
            danger: true,
          })) onDelete();
        }}>{tr("Delete team")}</Button>
      </div>
    </details>
  );
}

function TokensSection() {
  const client = useQueryClient();
  const config = useConfig();
  const tokens = useQuery({ queryKey: ["tokens"], queryFn: api.tokens });
  const [name, setName] = useState("");
  const [createdSecret, setCreatedSecret] = useState("");

  const create = useMutation({
    mutationFn: () => api.createToken(name),
    onSuccess: async (res) => {
      setName("");
      setCreatedSecret(res.secret);
      toast.success(tr("CI token created"));
      await client.invalidateQueries({ queryKey: ["tokens"] });
    },
  });

  const revoke = useMutation({
    mutationFn: (id: string) => api.deleteToken(id),
    onSuccess: async () => {
      toast.success(tr("Token revoked"));
      await client.invalidateQueries({ queryKey: ["tokens"] });
    },
  });

  const ciSnippet = `TRACEBENCH_TOKEN=${createdSecret || "<your-token>"} \\
tracebench test --publish ${location.origin} --share --pr-comment report.md`;

  return (
    <section>
      <h2>{tr("CI publish tokens")}</h2>
      <p className="fine">
        {config?.activeTeam
          ? tr("Tokens created here publish CI runs into team {0}.", config.activeTeam.name)
          : tr("Use a token in GitHub Actions to publish eval runs and generate PR comments.")}
      </p>

      <form className="row" onSubmit={(e) => {
        e.preventDefault();
        if (name.trim()) create.mutate();
      }}>
        <Input
          placeholder={tr("Token name (e.g. GitHub Actions)")}
          required
          maxLength={80}
          className="max-w-xs"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <Button type="submit" disabled={create.isPending || !name.trim()}>{create.isPending ? tr("Creating…") : tr("Create token")}</Button>
      </form>

      {createdSecret && (
        <div className="grid gap-2">
          <p className="fine">{tr("Copy it now: it won't be shown again.")}</p>
          <Copy text={createdSecret} />
        </div>
      )}

      {!!tokens.data?.length && (
        <ul className="team-members">
          {tokens.data.map((t) => (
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
      )}

      <details>
        <summary>{tr("Publish from CI / GitHub Actions")}</summary>
        <div className="mt-2">
          <Copy text={ciSnippet} />
        </div>
      </details>
    </section>
  );
}

/** Every link that opens without signing in, so none is left behind by accident. */
function SharesSection() {
  const client = useQueryClient();
  const shares = useQuery({ queryKey: ["shares"], queryFn: api.shares });
  const revoke = useMutation({
    mutationFn: (token: string) => api.deleteShare(token),
    onSuccess: async () => {
      toast.success(tr("Link revoked"));
      await client.invalidateQueries({ queryKey: ["shares"] });
    },
  });
  const copy = (token: string) => {
    const url = `${location.origin}/share/${token}`;
    navigator.clipboard?.writeText(url).then(() => toast.success(tr("Share link copied"), { description: url }), () => toast(url));
  };
  const nameOf = (s: SharedItem) => (s.version ? `${s.name} · v${s.version}` : s.name || tr("Unnamed run"));
  return (
    <section>
      <h2>{tr("Shared links")}</h2>
      <p className="fine">{tr("Anyone with one of these links can see that run or report, without an account.")}</p>
      {shares.error && !shares.data && <p className="error">{shares.error.message}</p>}
      {shares.data?.length === 0 && <p className="fine">{tr("Nothing is shared. The Share button of a run or a version creates a link.")}</p>}
      {!!shares.data?.length && (
        <ul className="team-members w-full">
          {shares.data.map((s) => (
            <li key={s.token} className="row">
              <Link to="/share/$token" params={{ token: s.token }} className="flex-1 [overflow-wrap:anywhere]">{nameOf(s)}</Link>
              <span className="fine">{s.kind === "trace" ? tr("Run") : tr("Report")} · {ago(s.createdAt)}</span>
              <Button type="button" size="xs" variant="ghost" aria-label={tr("Copy the link of {0}", nameOf(s))} onClick={() => copy(s.token)}><Icon name="copy" /></Button>
              <Button type="button" size="xs" variant="ghost" className="text-bad" aria-label={tr("Revoke the link of {0}", nameOf(s))} disabled={revoke.isPending} onClick={async () => {
                if (await confirm({ title: tr("Revoke link"), text: tr("Whoever has the link of {0} can't open it anymore.", nameOf(s)), action: tr("Revoke"), danger: true })) revoke.mutate(s.token);
              }}>{tr("Revoke")}</Button>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

export function JoinTeamPage() {
  const { token } = useParams({ from: "/join/$token" });
  const client = useQueryClient();
  const router = useRouter();
  const join = useMutation({
    mutationFn: () => api.joinTeam(token),
    onSuccess: async (team) => {
      toast.success(tr("Joined {0}", team.name));
      await client.invalidateQueries();
      await router.navigate({ to: "/" });
    },
  });

  // Once, also in development, where effects run twice.
  const joined = useRef("");
  useEffect(() => {
    if (joined.current === token) return;
    joined.current = token;
    join.mutate();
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
