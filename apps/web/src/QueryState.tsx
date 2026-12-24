import { type QueryClient, useIsFetching, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useEffect, useSyncExternalStore } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { outOfDate } from "./data/client";
import { lang, tr } from "./i18n";

type Asked<T> = { data: T | undefined; error: Error | null; isFetching: boolean; refetch: () => unknown };

/** Why a part of a page has nothing to show. A whole page uses `Failed`. */
export function LoadError({ title, query }: { title: string; query: Asked<unknown> }) {
  if (!query.error || query.data !== undefined) return null;
  return (
    <div className="row" role="alert">
      <p className="error">{title}: {query.error.message}</p>
      <Button type="button" size="xs" variant="outline" disabled={query.isFetching} onClick={() => void query.refetch()}>{tr("Try again")}</Button>
    </div>
  );
}

/**
 * A part of a page with its own data: loading, failed, empty or loaded. Once loaded it stays,
 * also while it refreshes or if that fails, which `Refreshing` and `OutOfDate` tell for all the page.
 */
export function QueryState<T>({ query, loading, failed, empty, children }: {
  query: Asked<T[]>; loading: string; failed: string; empty?: ReactNode; children: (data: T[]) => ReactNode;
}) {
  if (query.data) return query.data.length > 0 ? children(query.data) : empty;
  if (query.error) return <LoadError title={failed} query={query} />;
  return <p className="fine waiting" role="status">{loading}</p>;
}

/** A line on top of the page while what it shows is being refreshed. A fast answer never shows it. */
export function Refreshing() {
  const on = useIsFetching({ type: "active", predicate: (q) => q.state.data !== undefined }) > 0;
  return <div className="refreshing" data-on={on} aria-hidden="true" />;
}

/** When the oldest data that couldn't be refreshed is from, or 0 if all is up to date. */
const staleSince = (client: QueryClient) => {
  const old = client.getQueryCache().getAll().filter((q) => q.isActive() && outOfDate(q));
  return old.length > 0 ? Math.min(...old.map((q) => q.state.dataUpdatedAt)) : 0;
};

/** The page keeps what it has when a refresh fails, and this says so. */
export function OutOfDate() {
  const client = useQueryClient();
  const since = useSyncExternalStore((changed) => client.getQueryCache().subscribe(changed), () => staleSince(client));
  useEffect(() => {
    if (!since) return;
    const id = toast(tr("The latest data couldn't be loaded, so this page may be out of date."), {
      id: "out-of-date",
      description: tr("What you see is from {0}.", new Date(since).toLocaleTimeString(lang, { hour: "numeric", minute: "2-digit" })),
      duration: Infinity,
      position: "top-center", // away from the buttons at the bottom of the page
      action: {
        label: tr("Try again"),
        onClick: (e) => {
          e.preventDefault(); // it closes once the data arrives
          void client.refetchQueries({ type: "active", predicate: outOfDate });
        },
      },
    });
    return () => void toast.dismiss(id);
  }, [since, client]);
  return null;
}
