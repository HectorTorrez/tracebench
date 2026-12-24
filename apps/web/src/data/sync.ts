import type { InfiniteData, QueryClient, QueryKey } from "@tanstack/react-query";
import type { Config, ProjectSummary, TraceSummary } from "../api";
import { keys } from "./keys";

/**
 * What each write leaves old in the cache. It follows what the server does: deleting a trace,
 * for instance, also deletes its shared links. Only what is on screen is asked for again; the
 * rest is marked as old and refreshed when a page needs it.
 */
const refresh = async (client: QueryClient, ...old: QueryKey[]) => {
  await Promise.all(old.map((queryKey) => client.invalidateQueries({ queryKey })));
};

export const sync = {
  /** The examples come with runs. */
  projectAdded: (client: QueryClient) => refresh(client, keys.projects.list, keys.traces.lists),

  /** The list of shared links has the names of the projects. */
  projectSaved: (client: QueryClient, id: string) => refresh(client, keys.projects.detail(id), keys.projects.list, keys.shares),

  /** Call it once its page is closed: an open one would ask for a project that isn't there. */
  projectDeleted: (client: QueryClient, id: string) => {
    client.removeQueries({ queryKey: keys.projects.detail(id) });
    client.removeQueries({ queryKey: keys.projects.progress(id) });
    return refresh(client, keys.projects.list, keys.traces.all, keys.shares);
  },

  /** Its runs are replaced by new ones. */
  projectReset: (client: QueryClient, id: string) => refresh(client, keys.projects.detail(id), keys.projects.list, keys.traces.all, keys.shares),

  /** A run ended, here or in another tab. */
  testsRan: (client: QueryClient, id: string) => refresh(client, keys.projects.detail(id), keys.projects.list, keys.traces.lists),

  /** Projects show the traces their tests were made from. Call it once their pages are closed. */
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

  /** The server wrote these in the other language, and the errors were translated to it. */
  languageChanged: (client: QueryClient) =>
    client.invalidateQueries({ predicate: (q) => q.queryKey[0] === keys.config[0] || q.queryKey[0] === "rules" || q.state.status === "error" }),

  /** A model, a name or the members of a team. The projects and traces are the same. */
  accountChanged: (client: QueryClient) => refresh(client, keys.config, keys.teams),

  /**
   * Another team is active, so everything belongs to someone else. It is dropped, not only
   * marked as old: the data of one workspace must never show in another, not even for a moment.
   */
  workspaceSwitched: async (client: QueryClient) => {
    await sync.accountChanged(client);
    const account: unknown[] = [keys.config[0], keys.teams[0]];
    await client.resetQueries({ predicate: (q) => !account.includes(q.queryKey[0]) });
  },
};

/** Takes deleted things out of the lists at once, so the page that opens next doesn't show them. */
export const forget = {
  project: (client: QueryClient, id: string) =>
    client.setQueryData<ProjectSummary[]>(keys.projects.list, (old) => old?.filter((p) => p.id !== id)),
  traces: (client: QueryClient, ids: string[]) =>
    client.setQueriesData<InfiniteData<TraceSummary[]>>({ queryKey: keys.traces.pages }, (old) =>
      old && { ...old, pages: old.pages.map((page) => page.filter((t) => !ids.includes(t.id))) }),
};

export const isActiveTeam = (client: QueryClient, id: string) => client.getQueryData<Config>(keys.config)?.activeTeam?.id === id;
