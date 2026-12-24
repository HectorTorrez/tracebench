import { Link, useParams, useRouter } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ago, type SharedItem, type Team, traceEnv } from "./api";
import {
  useConfig, useCreateTeam, useDeleteTeam, useInviteToTeam, useJoinTeam, useNewTeamTraceKey, useRemoveMember, useSaveTeamModel, useSwitchTeam, useTeams,
} from "./data/account";
import { useCreateToken, useRevokeShare, useRevokeToken, useShares, useTokens } from "./data/shares";
import { tr } from "./i18n";
import { QueryState } from "./QueryState";
import { confirm, Copy, Field, Icon, Page, Picker } from "./ui";

const roleName = (role: "owner" | "member") => (role === "owner" ? tr("Owner") : tr("Member"));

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
  const teamsQuery = useTeams();
  const [name, setName] = useState("");
  const [inviteUrl, setInviteUrl] = useState<{ teamId: string; url: string }>();

  const create = useCreateTeam({
    onSuccess: (t) => {
      setName("");
      toast.success(tr("Team created"), { description: t.name });
    },
  });
  const switchTo = useSwitchTeam({ onSuccess: () => toast.success(tr("Switched workspace")) });
  const invite = useInviteToTeam({
    onSuccess: (res, teamId) => {
      const full = `${location.origin}${res.url}`;
      setInviteUrl({ teamId, url: full });
      navigator.clipboard?.writeText(full).then(() => toast.success(tr("Invite link copied")), () => {});
    },
  });
  const removeMember = useRemoveMember({ onSuccess: () => toast.success(tr("Member removed")) });
  const deleteTeam = useDeleteTeam({ onSuccess: () => toast.success(tr("Team deleted")) });
  const activeId = teamsQuery.data ? teamsQuery.data.activeTeamId ?? "" : config?.activeTeam?.id ?? "";

  return (
    <section>
      <h2>{tr("Teams")}</h2>
      <p className="fine">{tr("Every team has its own shared projects, traces, CI tokens and model key.")}</p>

      <form className="row" onSubmit={(e) => {
        e.preventDefault();
        if (name.trim()) create.mutate(name);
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

      <QueryState
        query={{ ...teamsQuery, data: teamsQuery.data?.teams }}
        loading={tr("Loading teams…")}
        failed={tr("Couldn't open your teams")}
        empty={<p className="fine">{tr("You aren't in any team yet. Create one to share your work.")}</p>}
      >{(teams) => (
        <div className="team-list">
          {teams.map((t: Team) => (
            <div key={t.id} className="panel team-card">
              <div className="row">
                <strong>{t.name}</strong>
                <Badge variant="outline">{roleName(t.role)}</Badge>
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
                      <span className="fine">{roleName(m.role)}</span>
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
                <TeamOwnerControls team={t} models={config?.models ?? []} onDelete={() => deleteTeam.mutate(t.id)} deleting={deleteTeam.isPending} />
              )}
            </div>
          ))}
        </div>
      )}</QueryState>
    </section>
  );
}

function TeamOwnerControls({ team, models, onDelete, deleting }: { team: Team; models: string[]; onDelete: () => void; deleting: boolean }) {
  const [model, setModel] = useState(team.model ?? "");
  const [key, setKey] = useState("");
  const saveModel = useSaveTeamModel(team.id, {
    onSuccess: () => {
      setKey("");
      toast.success(tr("Model saved"));
    },
  });
  const traceKey = useNewTeamTraceKey(team.id);

  return (
    <details className="pt-2 border-t">
      <summary>{tr("Team model, OTLP key & danger zone")}</summary>
      <div className="fields mt-3">
        <form className="fields plain" onSubmit={(e) => {
          e.preventDefault();
          saveModel.mutate({ model, key });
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
      <h2>{tr("CI publish tokens")}</h2>
      <p className="fine">
        {config?.activeTeam
          ? tr("Tokens created here publish CI runs into team {0}.", config.activeTeam.name)
          : tr("Use a token in GitHub Actions to publish eval runs and generate PR comments.")}
      </p>

      <form className="row" onSubmit={(e) => {
        e.preventDefault();
        if (name.trim()) create.mutate(name);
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

      <QueryState query={tokens} loading={tr("Loading tokens…")} failed={tr("Couldn't open the tokens")} empty={<p className="fine">{tr("There are no tokens yet.")}</p>}>{(list) => (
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
  const shares = useShares();
  const revoke = useRevokeShare({ onSuccess: () => toast.success(tr("Link revoked")) });
  const copy = (token: string) => {
    const url = `${location.origin}/share/${token}`;
    navigator.clipboard?.writeText(url).then(() => toast.success(tr("Share link copied"), { description: url }), () => toast(url));
  };
  const nameOf = (s: SharedItem) => (s.version ? `${s.name} · v${s.version}` : s.name || tr("Unnamed run"));
  return (
    <section>
      <h2>{tr("Shared links")}</h2>
      <p className="fine">{tr("Anyone with one of these links can see that run or report, without an account.")}</p>
      <QueryState
        query={shares}
        loading={tr("Loading links…")}
        failed={tr("Couldn't open the shared links")}
        empty={<p className="fine">{tr("Nothing is shared. The Share button of a run or a version creates a link.")}</p>}
      >{(list) => (
        <ul className="team-members w-full">
          {list.map((s) => (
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

  // Once, also in development, where effects run twice.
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
