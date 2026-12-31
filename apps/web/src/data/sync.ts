import type { InfiniteData, QueryClient, QueryKey } from "@tanstack/react-query";
import type { Config, ProjectSummary, TraceSummary } from "../api";
import { keys } from "./keys";

const refresh = async (client: QueryClient, ...old: QueryKey[]) => {
  await Promise.all(old.map((queryKey) => client.invalidateQueries({ queryKey })));
};

export const sync = {
  projectAdded: (client: QueryClient) => refresh(client, keys.projects.list, keys.traces.lists),

  projectSaved: (client: QueryClient, id: string) => refresh(client, keys.projects.detail(id), keys.projects.list, keys.shares),

  projectDeleted: (client: QueryClient, id: string) => {
    client.removeQueries({ queryKey: keys.projects.detail(id) });
    client.removeQueries({ queryKey: keys.projects.progress(id) });
    return refresh(client, keys.projects.list, keys.traces.all, keys.shares);
  },

  projectReset: (client: QueryClient, id: string) => refresh(client, keys.projects.detail(id), keys.projects.list, keys.traces.all, keys.shares),

  testsRan: (client: QueryClient, id: string) => refresh(client, keys.projects.detail(id), keys.projects.list, keys.traces.lists),

  tracesDeleted: (client: QueryClient, ids: string[]) => {
    for (const id of ids) {
      client.removeQueries({ queryKey: keys.traces.detail(id) });
      client.removeQueries({ queryKey: keys.traces.draft(id) });
    }
    return refresh(client, keys.traces.lists, keys.projects.details, keys.shares);
  },

  shareRevoked: (client: QueryClient, token: string) => {
    client.removeQueries({ queryKey: keys.publicShare(token) });
    return refresh(client, keys.shares);
  },

  languageChanged: (client: QueryClient) =>
    client.invalidateQueries({ predicate: (q) => q.queryKey[0] === keys.config[0] || q.queryKey[0] === "rules" || q.state.status === "error" }),

  accountChanged: (client: QueryClient) => refresh(client, keys.config, keys.teams),

  workspaceSwitched: async (client: QueryClient) => {
    await sync.accountChanged(client);
    const account: unknown[] = [keys.config[0], keys.teams[0]];
    await client.resetQueries({ predicate: (q) => !account.includes(q.queryKey[0]) });
  },
};

export const forget = {
  project: (client: QueryClient, id: string) =>
    client.setQueryData<ProjectSummary[]>(keys.projects.list, (old) => old?.filter((p) => p.id !== id)),
  traces: (client: QueryClient, ids: string[]) =>
    client.setQueriesData<InfiniteData<TraceSummary[]>>({ queryKey: keys.traces.pages }, (old) =>
      old && { ...old, pages: old.pages.map((page) => page.filter((t) => !ids.includes(t.id))) }),
};

export const isActiveTeam = (client: QueryClient, id: string) => client.getQueryData<Config>(keys.config)?.activeTeam?.id === id;
