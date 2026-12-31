import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type APIToken, api, type ShareLink } from "../api";
import type { After } from "./client";
import { keys } from "./keys";
import { sync } from "./sync";

export const useShares = () => useQuery({ queryKey: keys.shares, queryFn: api.shares });

export const usePublicShare = (token: string, run?: string) =>
  useQuery({ queryKey: keys.publicShare(token, run), queryFn: () => api.publicShare(token, run), staleTime: 60_000 });

export function useCreateShare({ onSuccess }: { onSuccess: After<ShareLink> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: api.createShare,
    onSuccess: async (link) => {
      onSuccess(link);
      await client.invalidateQueries({ queryKey: keys.shares });
    },
  });
}

export function useRevokeShare({ onSuccess }: { onSuccess: After<unknown> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: api.deleteShare,
    onSuccess: async (_, token) => {
      onSuccess(undefined);
      await sync.shareRevoked(client, token);
    },
  });
}

export const useTokens = () => useQuery({ queryKey: keys.tokens, queryFn: api.tokens });

export function useCreateToken({ onSuccess }: { onSuccess: After<{ token: APIToken; secret: string }> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: api.createToken,
    gcTime: 0,
    onSuccess: async (created) => {
      onSuccess(created);
      await client.invalidateQueries({ queryKey: keys.tokens });
    },
  });
}

export function useRevokeToken({ onSuccess }: { onSuccess: After<unknown> }) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: api.deleteToken,
    onSuccess: async () => {
      onSuccess(undefined);
      await client.invalidateQueries({ queryKey: keys.tokens });
    },
  });
}
