import "@fontsource-variable/dm-sans";
import "@fontsource/ibm-plex-mono/latin-400.css";
import "@fontsource/ibm-plex-mono/latin-500.css";
import "./styles.css";
import { MutationCache, type Query, QueryClient, QueryClientProvider, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createRootRoute, createRoute, createRouter, type ErrorComponentProps, lazyRouteComponent, Link, Outlet, RouterProvider, useRouterState } from "@tanstack/react-router";
import { lazy, StrictMode, Suspense, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { toast } from "sonner";
import { Toaster } from "@/components/ui/sonner";
import { api, ApiError, useConfig, useConfigQuery } from "./api";
import { Failed } from "./Failed";
import { Loading } from "./Loading";
import { ProjectsPage } from "./Projects";
import { setTheme, useTheme } from "./theme";
import { Confirm, Icon, KEYS, Picker, Segments, type Tab } from "./ui";
import { tr, lang, setLang, type Lang } from "./i18n";

// Only the first page comes with the app. The others arrive when a link to them is pointed at.
const Palette = lazy(() => import("./Palette"));
const SignIn = lazy(() => import("./Account").then((m) => ({ default: m.SignIn })));

function Shell() {
  const path = useRouterState({ select: (s) => (s.resolvedLocation ?? s.location).pathname });
  // Shared links open without signing in.
  return path.startsWith("/share/") ? <Outlet /> : <App />;
}

function App() {
  const { data: config, error, refetch } = useConfigQuery();
  if (!config && error) return <main className="alone"><Failed title={tr("Couldn't open TraceBench")} error={error} retry={() => void refetch()} /></main>;
  if (!config) return <main className="alone"><Loading /></main>;
  if (config.accounts && !config.user) return <main className="alone"><header><Brand /><Language /></header><Suspense><SignIn /></Suspense></main>;
  return (
    <div className="shell">
      <aside className="side" aria-label={tr("Menu")}>
        <Brand />
        <Search />
        {config.accounts && config.user && <TeamSwitcher />}
        <nav aria-label={tr("Main")}>
          <Link to="/" activeOptions={{ exact: true }}><Icon name="projects" /> {tr("Projects")}</Link>
          <Link to="/traces"><Icon name="traces" /> {tr("Traces")}</Link>
          <Link to="/team"><Icon name="team" /> {config.accounts ? tr("Team & CI") : tr("CI & Sharing")}</Link>
          {config.user && <Link to="/account"><Icon name="account" /> {tr("Account")}</Link>}
        </nav>
        <SideProjects />
        <div className="side-foot">
          {config.workspace && (
            <p className="workspace" title={config.workspace.root}>
              <span>{tr("Local workspace")}</span>
              <code>{config.workspace.name}</code>
            </p>
          )}
          <p className="model">
            <span>{tr("Model")}</span>
            {config.simulated ? tr("Simulated, free") : config.model}
          </p>
        </div>
        <Prefs />
      </aside>
      <Content />
      {/* A phone has no room for them on top. */}
      <footer className="foot-prefs"><Language /><ThemePicker /></footer>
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

function TeamSwitcher() {
  const config = useConfig();
  const qc = useQueryClient();
  const teams = config?.teams ?? [];
  const activeId = config?.activeTeam?.id ?? "";
  const sw = useMutation({
    mutationFn: (teamId: string) => api.switchTeam(teamId),
    onSuccess: async () => {
      await qc.invalidateQueries();
    },
  });
  if (teams.length === 0) return null;
  return (
    <div className="team-switcher">
      <Picker
        size="sm"
        aria-label={tr("Workspace")}
        value={activeId || "personal"}
        disabled={sw.isPending}
        onChange={(v) => sw.mutate(v === "personal" ? "" : v)}
        options={[
          { value: "personal", label: tr("Personal (@{0})", config?.user?.login ?? "") },
          ...teams.map((t) => ({ value: t.id, label: t.name })),
        ]}
      />
    </div>
  );
}

const isTyping = (el: EventTarget | null) => el instanceof HTMLElement && (el.isContentEditable || el.matches("input, textarea, select, [role=combobox]"));

/** Opens the palette, with a click or with the keyboard. */
function Search() {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
        // On top of another dialog it would take the person away from what they were writing.
        if (!document.querySelector("[role=dialog]:not(.palette), [role=alertdialog]")) setOpen((is) => !is);
      } else if (e.key === "/" && !e.metaKey && !e.ctrlKey && !e.altKey && !isTyping(e.target) && !document.querySelector("[role=dialog], [role=alertdialog]")) {
        e.preventDefault();
        const field = document.querySelector<HTMLInputElement>("main input[type=search]");
        if (field) field.focus();
        else setOpen(true);
      }
    };
    addEventListener("keydown", onKey);
    return () => removeEventListener("keydown", onKey);
  }, []);
  return (
    <>
      <button type="button" className="side-search" onClick={() => setOpen(true)} aria-label={tr("Search")} aria-keyshortcuts="Meta+K Control+K">
        <Icon name="search" /><span>{tr("Search")}</span><kbd>{KEYS.command}K</kbd>
      </button>
      {open && <Suspense><Palette onClose={() => setOpen(false)} /></Suspense>}
    </>
  );
}

const Prefs = () => <div className="prefs"><Language /><ThemePicker /></div>;

function ThemePicker() {
  return (
    <Segments
      label={tr("Theme")}
      value={useTheme()}
      onChange={setTheme}
      options={[
        { value: "light", label: <Icon name="light" />, name: tr("Light") },
        { value: "dark", label: <Icon name="dark" />, name: tr("Dark") },
        { value: "system", label: <Icon name="system" />, name: tr("Like the system") },
      ]}
    />
  );
}

function Language() {
  return (
    <div className="language">
      <Picker size="sm" aria-label={tr("Language")} value={lang} onChange={(v) => setLang(v as Lang)} options={[{ value: "es", label: "Español" }, { value: "en", label: "English" }]} />
    </div>
  );
}

function SideProjects() {
  const workspace = !!useConfig()?.workspace;
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects, refetchInterval: workspace ? 2_500 : false });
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

const text = (v: unknown) => (typeof v === "string" && v !== "" ? v : undefined);

const projects = createRoute({
  getParentRoute: () => root,
  path: "/",
  validateSearch: (s: Record<string, unknown>): { create?: true } => (s.create === true ? { create: true } : {}),
  component: ProjectsPage,
});
const bench = createRoute({
  getParentRoute: () => root,
  path: "/projects/$id",
  loader: ({ params: { id } }) => void client.prefetchQuery({ queryKey: ["project", id], queryFn: () => api.project(id) }),
  component: lazyRouteComponent(() => import("./Bench"), "BenchRoute"),
});
const setup = createRoute({
  getParentRoute: () => root,
  path: "/projects/$id/setup",
  validateSearch: (s: Record<string, unknown>): { tab: Tab } => ({ tab: s.tab === "tools" || s.tab === "settings" ? s.tab : "cases" }),
  component: lazyRouteComponent(() => import("./Setup"), "SetupRoute"),
});
const traces = createRoute({
  getParentRoute: () => root,
  path: "/traces",
  validateSearch: (s: Record<string, unknown>): { view?: "runs"; q?: string; status?: "failed" | "ok"; project?: string } => ({
    ...(s.view === "runs" ? { view: "runs" } : {}),
    ...(text(s.q) ? { q: text(s.q) } : {}),
    ...(s.status === "failed" || s.status === "ok" ? { status: s.status } : {}),
    ...(text(s.project) ? { project: text(s.project) } : {}),
  }),
  component: lazyRouteComponent(() => import("./Traces"), "TracesPage"),
});
const account = createRoute({ getParentRoute: () => root, path: "/account", component: lazyRouteComponent(() => import("./Account"), "AccountPage") });
const team = createRoute({ getParentRoute: () => root, path: "/team", component: lazyRouteComponent(() => import("./Team"), "TeamPage") });
const joinTeam = createRoute({ getParentRoute: () => root, path: "/join/$token", component: lazyRouteComponent(() => import("./Team"), "JoinTeamPage") });
const share = createRoute({
  getParentRoute: () => root,
  path: "/share/$token",
  validateSearch: (s: Record<string, unknown>): { run?: string } => (text(s.run) ? { run: text(s.run) } : {}),
  component: lazyRouteComponent(() => import("./Share"), "SharePage"),
});
const replay = createRoute({
  getParentRoute: () => root,
  path: "/traces/$id",
  validateSearch: (s: Record<string, unknown>): { step?: string } => (typeof s.step === "string" ? { step: s.step } : {}),
  loader: ({ params: { id } }) => void client.prefetchQuery({ queryKey: ["trace", id], queryFn: () => api.trace(id) }),
  component: lazyRouteComponent(() => import("./Replay"), "ReplayRoute"),
});

/** The menu stays, so there is always a way out. */
const Broken = ({ error }: ErrorComponentProps) => <Failed title={tr("Something broke on this page")} error={error instanceof Error ? error : new Error(String(error))} retry={() => void router.invalidate()} />;

const router = createRouter({
  routeTree: root.addChildren([projects, bench, setup, traces, replay, account, team, joinTeam, share]),
  scrollRestoration: true,
  defaultPreload: "intent",
  defaultPreloadDelay: 60,
  defaultPendingComponent: () => <Loading />,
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
      // What the server refuses once, it refuses twice.
      retry: (failures, e) => failures < 1 && !(e instanceof ApiError && e.status < 500),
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

function Toasts() {
  const theme = useTheme();
  return (
    <Toaster theme={theme} position={matchMedia("(max-width: 600px)").matches ? "top-center" : "bottom-right"} duration={6_000} closeButton containerAriaLabel={tr("Notifications")} toastOptions={{ closeButtonAriaLabel: tr("Close") }} />
  );
}

// On a phone the buttons of a dialog are at the bottom, so toasts go on top.
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
      <Confirm />
      <Toasts />
    </QueryClientProvider>
  </StrictMode>,
);
