import "@fontsource-variable/dm-sans";
import "@fontsource/ibm-plex-mono/400.css";
import "@fontsource/ibm-plex-mono/500.css";
import "./styles.css";
import { MutationCache, type Query, QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { createRootRoute, createRoute, createRouter, type ErrorComponentProps, Link, Outlet, RouterProvider, useRouterState } from "@tanstack/react-router";
import { StrictMode, useEffect, useRef, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { toast } from "sonner";
import { Toaster } from "@/components/ui/sonner";
import { AccountPage, SignIn } from "./Account";
import { api, useConfigQuery } from "./api";
import { BenchPage } from "./Bench";
import { Failed } from "./Failed";
import { ProjectsPage } from "./Projects";
import { ReplayPage } from "./Replay";
import { SetupPage } from "./Setup";
import { TracesPage } from "./Traces";
import { Confirm, Icon, Picker, type Tab } from "./ui";
import { tr, lang, setLang, type Lang } from "./i18n";

function Shell() {
  const { data: config, error, refetch } = useConfigQuery();
  if (!config && error) return <main className="alone"><Failed title={tr("Couldn't open TraceBench")} error={error} retry={() => void refetch()} /></main>;
  if (!config) return <main className="alone"><p className="notice">{tr("Loading…")}</p></main>;
  if (config.accounts && !config.user) return <main className="alone"><header><Brand /><Language /></header><SignIn /></main>;
  return (
    <div className="shell">
      <aside className="side" aria-label={tr("Menu")}>
        <Brand />
        <nav aria-label={tr("Main")}>
          <Link to="/" activeOptions={{ exact: true }}><Icon name="projects" /> {tr("Projects")}</Link>
          <Link to="/traces"><Icon name="traces" /> {tr("Traces")}</Link>
          {config.user && <Link to="/account"><Icon name="account" /> {tr("Account")}</Link>}
        </nav>
        <SideProjects />
        <p className="model">
          <span>{tr("Model")}</span>
          {config.simulated ? tr("Simulated, free") : config.model}
        </p>
        <Language />
      </aside>
      <Content />
      <OutOfDate />
    </div>
  );
}

/** What part of a project the page shows, since all of them have the project's name on top. */
function sectionOf(path: string, tab: string | undefined) {
  if (!path.startsWith("/projects/")) return "";
  if (!path.endsWith("/setup")) return tr("Results");
  return tab === "tools" ? tr("Tools") : tab === "settings" ? tr("Settings") : tr("Tests");
}

/** The page. Its heading names the browser tab, and gets the focus when a link brings you here. */
function Content() {
  const path = useRouterState({ select: (s) => (s.resolvedLocation ?? s.location).pathname });
  const tab = useRouterState({ select: (s) => (s.resolvedLocation ?? s.location).search.tab });
  const main = useRef<HTMLElement>(null);
  const seen = useRef(path);
  useEffect(() => {
    const update = () => {
      const h1 = main.current?.querySelector("h1");
      if (!h1) return; // still loading
      const title = [h1.textContent, sectionOf(path, tab), "TraceBench"].filter(Boolean).join(" · ");
      if (document.title !== title) document.title = title;
      if (seen.current === path) return;
      seen.current = path;
      // A page may have put the focus somewhere better.
      const at = document.activeElement;
      if (at && at !== document.body && !at.closest(".side")) return;
      h1.tabIndex = -1;
      h1.style.outline = "none";
      h1.focus({ preventScroll: true });
    };
    update();
    const observer = new MutationObserver(update);
    observer.observe(main.current!, { childList: true, subtree: true, characterData: true });
    return () => observer.disconnect();
  }, [path, tab]);
  return <main ref={main}><Outlet /></main>;
}

/** Loaded once, but the last attempt to refresh it failed. */
const outOfDate = (q: Query) => q.state.status === "error" && q.state.data !== undefined;

/** The page keeps what it has when a refresh fails, and this says so. */
function OutOfDate() {
  const cache = client.getQueryCache();
  const old = useSyncExternalStore((changed) => cache.subscribe(changed), () => cache.getAll().some((q) => q.isActive() && outOfDate(q)));
  useEffect(() => {
    if (!old) return;
    const id = toast(tr("The latest data couldn't be loaded, so this page may be out of date."), {
      id: "out-of-date",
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
  }, [old]);
  return null;
}

const Brand = () => (
  <Link to="/" className="brand"><img src="/favicon.svg" alt="" width="24" height="24" /> TraceBench</Link>
);

function Language() {
  return (
    <div className="language">
      <Picker size="sm" aria-label={tr("Language")} value={lang} onChange={(v) => setLang(v as Lang)} options={[{ value: "es", label: "Español" }, { value: "en", label: "English" }]} />
    </div>
  );
}

function SideProjects() {
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects });
  if (!projects.data?.length) return null;
  return (
    <nav className="side-projects" aria-label={tr("Your projects")}>
      <h2>{tr("Your projects")}</h2>
      {projects.data.map((p) => (
        <Link key={p.id} to="/projects/$id" params={{ id: p.id }}>
          <span>{p.name}</span>
          {p.current > 0 && <small data-ok={p.passing === p.cases}>{p.passing}/{p.cases}</small>}
        </Link>
      ))}
    </nav>
  );
}

const root = createRootRoute({
  component: Shell,
  notFoundComponent: () => (
    <div className="grid justify-items-start gap-3 py-8">
      <h1>{tr("There is nothing here")}</h1>
      <Link to="/">{tr("See all projects")}</Link>
    </div>
  ),
});

const projects = createRoute({ getParentRoute: () => root, path: "/", component: ProjectsPage });
const bench = createRoute({
  getParentRoute: () => root,
  path: "/projects/$id",
  component: function Bench() {
    const { id } = bench.useParams();
    return <BenchPage key={id} id={id} />;
  },
});
const setup = createRoute({
  getParentRoute: () => root,
  path: "/projects/$id/setup",
  validateSearch: (s: Record<string, unknown>): { tab: Tab } => ({ tab: s.tab === "tools" || s.tab === "settings" ? s.tab : "cases" }),
  component: function Setup() {
    const { id } = setup.useParams();
    return <SetupPage key={id} id={id} tab={setup.useSearch().tab} />;
  },
});
const traces = createRoute({
  getParentRoute: () => root,
  path: "/traces",
  validateSearch: (s: Record<string, unknown>): { view?: "runs" } => (s.view === "runs" ? { view: "runs" } : {}),
  component: function Traces() {
    return <TracesPage view={traces.useSearch().view ?? "received"} />;
  },
});
const account = createRoute({ getParentRoute: () => root, path: "/account", component: AccountPage });
const replay = createRoute({
  getParentRoute: () => root,
  path: "/traces/$id",
  validateSearch: (s: Record<string, unknown>): { step?: string } => (typeof s.step === "string" ? { step: s.step } : {}),
  component: function Replay() {
    const { id } = replay.useParams();
    return <ReplayPage key={id} id={id} />;
  },
});

/** The menu stays, so there is always a way out. */
const Broken = ({ error }: ErrorComponentProps) => <Failed title={tr("Something broke on this page")} error={error instanceof Error ? error : new Error(String(error))} retry={() => void router.invalidate()} />;

const router = createRouter({
  routeTree: root.addChildren([projects, bench, setup, traces, replay, account]),
  scrollRestoration: true,
  defaultErrorComponent: Broken,
});
declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

const client = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 5_000,
      retry: 1,
      networkMode: "always", // the server is usually this computer, which needs no connection
      refetchInterval: (q) => (outOfDate(q as Query) ? 5_000 : false),
    },
    mutations: { networkMode: "always" },
  },
  // Every action that fails says so in a toast, unless the page itself does. The same error
  // twice shows once.
  mutationCache: new MutationCache({
    onError: ({ message }, _vars, _ctx, mutation) => {
      if (mutation.meta?.quiet) return;
      const text = message.charAt(0).toUpperCase() + message.slice(1);
      const title = mutation.meta?.failed;
      if (typeof title === "string") toast.error(title, { id: message, description: text });
      else toast.error(text, { id: message });
    },
  }),
});

// On a phone the buttons of a dialog are at the bottom, so toasts go on top.
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
      <Confirm />
      <Toaster theme="system" position={matchMedia("(max-width: 600px)").matches ? "top-center" : "bottom-right"} duration={6_000} closeButton containerAriaLabel={tr("Notifications")} toastOptions={{ closeButtonAriaLabel: tr("Close") }} />
    </QueryClientProvider>
  </StrictMode>,
);
