import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type Team } from "../api";
import { tr } from "../i18n";
import type { After } from "./client";
import { keys } from "./keys";
import { isActiveTeam, sync } from "./sync";

/** It only changes with the writes below, which refresh it. */
const configQuery = queryOptions({ queryKey: keys.config, queryFn: api.config, staleTime: Infinity });
export const useConfigQuery = () => useQuery(configQuery);
export const useConfig = () => useConfigQuery().data;

/** How often to look for changes in the project files on disk, with `tracebench dev`. */
export const FILES_POLL = 2_500;

/** Live file status when running `tracebench dev` in a Git workspace. */
export const useProjectFiles = (enabled: boolean) =>
  useQuery({ queryKey: keys.files, queryFn: api.workspace, enabled, refetchInterval: enabled ? FILES_POLL : false });

export function useSaveModel({ onSuccess }: { onSuccess: After<unknown> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ model, key }: { model: string; key: string }) => api.setModel(model, key),
    meta: { failed: tr("The model wasn't saved") },
    onSuccess: async () => {
      onSuccess(undefined);
      await sync.accountChanged(client);
    },
  });
}

/** Keys are shown once, so they stay in the mutation and never go to the cache. */
export const useNewTraceKey = () => useMutation({ mutationFn: api.newTraceKey, gcTime: 0 });

/** It connects and leaves from a terminal, so the page has to ask. */
export const useComputer = () => useQuery({ queryKey: keys.computer, queryFn: api.computer, refetchInterval: 3_000 });

export function useNewConnectKey() {
  const client = useQueryClient();
  return useMutation({ mutationFn: api.newConnectKey, gcTime: 0, onSuccess: () => client.invalidateQueries({ queryKey: keys.computer }) });
}

export function useDisconnectComputer() {
  const client = useQueryClient();
  return useMutation({ mutationFn: api.disconnectComputer, onSuccess: () => client.invalidateQueries({ queryKey: keys.computer }) });
}

// Both load the app again, which empties the cache.
const leave = { onSuccess: () => location.assign("/") };
export const useLogout = () => useMutation({ mutationFn: api.logout, ...leave });
export const useDeleteAccount = () => useMutation({ mutationFn: api.deleteAccount, ...leave });

export function useTeams() {
  const config = useConfig();
  return useQuery({
    queryKey: keys.teams,
    queryFn: api.teams,
    // The config has their names, so only the members are missing.
    placeholderData: config?.teams?.length ? { teams: config.teams, activeTeamId: config.activeTeam?.id } : undefined,
  });
}

/** The new team is the active one. */
export function useCreateTeam({ onSuccess }: { onSuccess: After<Team> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: api.createTeam,
    onSuccess: async (team) => {
      onSuccess(team);
      await sync.workspaceSwitched(client);
    },
  });
}

/** An empty id is the personal workspace. */
export function useSwitchTeam({ onSuccess }: { onSuccess?: After<unknown> } = {}) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: api.switchTeam,
    onSuccess: async () => {
      await sync.workspaceSwitched(client);
      onSuccess?.(undefined);
    },
  });
}

export function useJoinTeam({ onSuccess }: { onSuccess: After<Team> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: api.joinTeam,
    onSuccess: async (team) => {
      await sync.workspaceSwitched(client);
      await onSuccess(team);
    },
  });
}

/** It changes nothing that is shown, so there is nothing to refresh. */
export const useInviteToTeam = ({ onSuccess }: { onSuccess: After<{ url: string }, string> }) =>
  useMutation({ mutationFn: api.createTeamInvite, onSuccess: (res, teamId) => void onSuccess(res, teamId) });

/** Whoever leaves the active team goes back to the personal workspace. */
export function useRemoveMember({ onSuccess }: { onSuccess: After<unknown> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ teamId, userId }: { teamId: string; userId: string; self: boolean }) => api.removeTeamMember(teamId, userId),
    onSuccess: async (_, { teamId, self }) => {
      onSuccess(undefined);
      await (self && isActiveTeam(client, teamId) ? sync.workspaceSwitched(client) : sync.accountChanged(client));
    },
  });
}

export function useDeleteTeam({ onSuccess }: { onSuccess: After<unknown> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: api.deleteTeam,
    onSuccess: async (_, teamId) => {
      onSuccess(undefined);
      await (isActiveTeam(client, teamId) ? sync.workspaceSwitched(client) : sync.accountChanged(client));
    },
  });
}

export function useSaveTeamModel(teamId: string, { onSuccess }: { onSuccess: After<unknown> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ model, key }: { model: string; key: string }) => api.setTeamModel(teamId, model, key),
    onSuccess: async () => {
      onSuccess(undefined);
      await sync.accountChanged(client);
    },
  });
}

export const useNewTeamTraceKey = (teamId: string) => useMutation({ mutationFn: () => api.newTeamTraceKey(teamId), gcTime: 0 });
