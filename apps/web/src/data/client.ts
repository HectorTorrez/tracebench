import { type Mutation, MutationCache, type Query, QueryClient } from "@tanstack/react-query";
import { ApiError } from "../api";

export const outOfDate = (q: Pick<Query, "state">) => q.state.status === "error" && q.state.data !== undefined;

const RECOVER = 5_000;
export const recover = (q: Pick<Query, "state">) => (outOfDate(q) ? RECOVER : false);

export const createClient = (onError: (error: Error, mutation: Mutation<unknown, unknown, unknown>) => void) => new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 5_000,
      retry: (failures, e) => failures < 1 && !(e instanceof ApiError && e.status < 500),
      networkMode: "always",
      refetchInterval: (q) => recover(q as Query),
    },
    mutations: { networkMode: "always" },
  },
  mutationCache: new MutationCache({
    onError: (error, _vars, _ctx, mutation) => {
      if (!mutation.meta?.quiet) onError(error, mutation);
    },
  }),
});

export type After<Data, Vars = void> = (data: Data, vars: Vars) => unknown;
