import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type Team } from "../api";
import { tr } from "../i18n";
import type { After } from "./client";
import { keys } from "./keys";
import { isActiveTeam, sync } from "./sync";

const configQuery = queryOptions({ queryKey: keys.config, queryFn: api.config, staleTime: Infinity });
export const useConfigQuery = () => useQuery(configQuery);
export const useConfig = () => useConfigQuery().data;

export const FILES_POLL = 2_500;

export const useProjectFiles = (enabled: boolean) =>
  useQuery({ queryKey: keys.files, queryFn: api.workspace, enabled, refetchInterval: enabled ? FILES_POLL : false });

export function useSaveModel({ onSuccess }: { onSuccess: After<unknown> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ model, key, baseUrl }: { model: string; key: string; baseUrl?: string }) => api.setModel(model, key, baseUrl),
    meta: { failed: tr("The model wasn't saved") },
    onSuccess: async () => {
      onSuccess(undefined);
      await sync.accountChanged(client);
    },
  });
}

export const useNewTraceKey = () => useMutation({ mutationFn: api.newTraceKey, gcTime: 0 });

export const useComputer = () => useQuery({ queryKey: keys.computer, queryFn: api.computer, refetchInterval: 3_000 });

export function useNewConnectKey() {
  const client = useQueryClient();
  return useMutation({ mutationFn: api.newConnectKey, gcTime: 0, onSuccess: () => client.invalidateQueries({ queryKey: keys.computer }) });
}

export function useDisconnectComputer() {
  const client = useQueryClient();
  return useMutation({ mutationFn: api.disconnectComputer, onSuccess: () => client.invalidateQueries({ queryKey: keys.computer }) });
}

const leave = { onSuccess: () => location.assign("/") };
export const useLogout = () => useMutation({ mutationFn: api.logout, ...leave });
export const useDeleteAccount = () => useMutation({ mutationFn: api.deleteAccount, ...leave });

export function useTeams() {
  const config = useConfig();
  return useQuery({
    queryKey: keys.teams,
    queryFn: api.teams,
    placeholderData: config?.teams?.length ? { teams: config.teams, activeTeamId: config.activeTeam?.id } : undefined,
  });
}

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

export const useInviteToTeam = ({ onSuccess }: { onSuccess: After<{ url: string }, string> }) =>
  useMutation({ mutationFn: api.createTeamInvite, onSuccess: (res, teamId) => void onSuccess(res, teamId) });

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
    mutationFn: ({ model, key, baseUrl }: { model: string; key: string; baseUrl?: string }) => api.setTeamModel(teamId, model, key, baseUrl),
    onSuccess: async () => {
      onSuccess(undefined);
      await sync.accountChanged(client);
    },
  });
}

export const useNewTeamTraceKey = (teamId: string) => useMutation({ mutationFn: () => api.newTeamTraceKey(teamId), gcTime: 0 });
