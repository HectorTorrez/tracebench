import { type Mutation, MutationCache, type Query, QueryClient } from "@tanstack/react-query";
import { ApiError } from "../api";

/** Loaded once, but the last attempt to refresh it failed. */
export const outOfDate = (q: Pick<Query, "state">) => q.state.status === "error" && q.state.data !== undefined;

/** How often to try again while what is on the page is out of date. */
const RECOVER = 5_000;
export const recover = (q: Pick<Query, "state">) => (outOfDate(q) ? RECOVER : false);

/** `onError` hears of every write that fails, except the ones with `meta.quiet`, which their page explains. */
export const createClient = (onError: (error: Error, mutation: Mutation<unknown, unknown, unknown>) => void) => new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 5_000,
      // What the server refuses once, it refuses twice.
      retry: (failures, e) => failures < 1 && !(e instanceof ApiError && e.status < 500),
      networkMode: "always", // the server is usually this computer, which needs no connection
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

/**
 * What a page does after a write, such as a toast or going somewhere. It runs even if the
 * component is gone, which the callbacks of `mutate` don't.
 */
export type After<Data, Vars = void> = (data: Data, vars: Vars) => unknown;
