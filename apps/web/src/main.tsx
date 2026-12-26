import "@fontsource-variable/inter-tight";
import "@fontsource/ibm-plex-mono/latin-400.css";
import "@fontsource/ibm-plex-mono/latin-500.css";
import "./styles.css";
import { QueryClientProvider } from "@tanstack/react-query";
import { createRootRoute, createRoute, createRouter, type ErrorComponentProps, lazyRouteComponent, Link, Outlet, RouterProvider, useRouterState } from "@tanstack/react-router";
import { type ComponentType, lazy, StrictMode, Suspense, useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { toast } from "sonner";
import { Toaster } from "@/components/ui/sonner";
import { useConfig, useConfigQuery, useSwitchTeam } from "./data/account";
import { createClient } from "./data/client";
import { sync } from "./data/sync";
import { projectQuery, useProjects } from "./data/projects";
import { traceQuery } from "./data/traces";
import { Failed } from "./Failed";
import { Loading } from "./Loading";
import { ProjectsPage } from "./Projects";
import { OutOfDate, Refreshing } from "./QueryState";
import { setTheme, useTheme } from "./theme";
import { Confirm, Hint, Icon, KEYS, Picker, Segments, type Tab } from "./ui";
import { tr, lang, onLang, setLang, useLang, type Lang } from "./i18n";

// Only the first page comes with the app. The others arrive when a link to them is pointed at.
const Palette = lazy(() => import("./Palette"));
const Landing = lazy(() => import("./landing/Landing").then((m) => ({ default: m.Landing })));
const SignIn = lazy(() => import("./landing/Landing").then((m) => ({ default: m.SignIn })));

function Shell() {
  useLang();
  const path = useRouterState({ select: (s) => (s.resolvedLocation ?? s.location).pathname });
  // Shared links and the landing page open without signing in.
  return path.startsWith("/share/") || path === "/welcome" ? <Outlet /> : <App />;
}

function App() {
  const { data: config, error, refetch } = useConfigQuery();
  const home = useRouterState({ select: (s) => s.location.pathname === "/" });
  if (!config && error) return <main className="alone"><Failed title={tr("Couldn't open TraceBench")} error={error} retry={() => void refetch()} /></main>;
  if (!config) return <main className="alone"><Loading /></main>;
  if (config.accounts && !config.user) return <Suspense>{home ? <Landing /> : <SignIn />}</Suspense>;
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
            <p title={config.workspace.root}>
              <span>{tr("Local workspace")}</span>
              <code>{config.workspace.name}</code>
            </p>
          )}
          <div>
            <span>{tr("Model")}{config.simulated && <Hint>{tr("The simulated model is free and always answers the same. Its times and costs are estimates.")}</Hint>}</span>
            {config.simulated ? tr("Simulated") : config.model}
          </div>
        </div>
        <Prefs />
      </aside>
      <Content />
      {/* A phone has no room for them on top. */}
      <footer className="foot-prefs"><Language /><ThemePicker /></footer>
      <Refreshing />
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

const Brand = () => (
  <Link to="/" className="brand"><img src="/favicon.svg" alt="" width="24" height="24" /> TraceBench</Link>
);

function TeamSwitcher() {
  const config = useConfig();
  const teams = config?.teams ?? [];
  const activeId = config?.activeTeam?.id ?? "";
  const sw = useSwitchTeam();
  if (teams.length === 0) return null;
  return (
    <div className="team-switcher">
      <Picker
        size="sm"
        aria-label={tr("Workspace")}
        value={(sw.isPending ? sw.variables : activeId) || "personal"}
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
  const projects = useProjects();
  if (!projects.data?.length) return null;
  return (
    <nav className="side-projects" aria-label={tr("Your projects")}>
      <h2>{tr("Your projects")}</h2>
      {projects.data.map((p) => (
        <Link key={p.id} to="/projects/$id" params={{ id: p.id }}>
          <span>{p.name}</span>
        </Link>
      ))}
    </nav>
  );
}

/** The router keeps the pages from drawing with the rest, so each one listens for itself. */
function translated(Page: ComponentType) {
  return function Translated() {
    useLang();
    return <Page />;
  };
}
const page = <K extends string>(load: () => Promise<Record<K, ComponentType>>, name: K) =>
  lazyRouteComponent(() => load().then((m) => ({ page: translated(m[name]) })), "page");

const root = createRootRoute({
  component: Shell,
  notFoundComponent: translated(() => (
    <div className="grid justify-items-start gap-3 py-8">
      <h1>{tr("There is nothing here")}</h1>
      <Link to="/">{tr("See all projects")}</Link>
    </div>
  )),
});

const text = (v: unknown) => (typeof v === "string" && v !== "" ? v : undefined);

const projects = createRoute({
  getParentRoute: () => root,
  path: "/",
  validateSearch: (s: Record<string, unknown>): { create?: true } => (s.create === true ? { create: true } : {}),
  component: translated(ProjectsPage),
});
const bench = createRoute({
  getParentRoute: () => root,
  path: "/projects/$id",
  validateSearch: (s: Record<string, unknown>): { show?: "failing" | "changed" } => (s.show === "failing" || s.show === "changed" ? { show: s.show } : {}),
  loader: ({ params: { id } }) => void client.prefetchQuery(projectQuery(id)),
  component: page(() => import("./Bench"), "BenchRoute"),
});
const setup = createRoute({
  getParentRoute: () => root,
  path: "/projects/$id/setup",
  validateSearch: (s: Record<string, unknown>): { tab: Tab } => ({ tab: s.tab === "tools" || s.tab === "settings" ? s.tab : "cases" }),
  component: page(() => import("./Setup"), "SetupRoute"),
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
  component: page(() => import("./Traces"), "TracesPage"),
});
const account = createRoute({ getParentRoute: () => root, path: "/account", component: page(() => import("./Account"), "AccountPage") });
const team = createRoute({ getParentRoute: () => root, path: "/team", component: page(() => import("./Team"), "TeamPage") });
const joinTeam = createRoute({ getParentRoute: () => root, path: "/join/$token", component: page(() => import("./Team"), "JoinTeamPage") });
/** The landing page for those who are already in, or on a server without accounts. */
const welcome = createRoute({ getParentRoute: () => root, path: "/welcome", component: page(() => import("./landing/Landing"), "Landing") });
const share = createRoute({
  getParentRoute: () => root,
  path: "/share/$token",
  validateSearch: (s: Record<string, unknown>): { run?: string } => (text(s.run) ? { run: text(s.run) } : {}),
  component: page(() => import("./Share"), "SharePage"),
});
const replay = createRoute({
  getParentRoute: () => root,
  path: "/traces/$id",
  validateSearch: (s: Record<string, unknown>): { step?: string } => (typeof s.step === "string" ? { step: s.step } : {}),
  loader: ({ params: { id } }) => void client.prefetchQuery(traceQuery(id)),
  component: page(() => import("./Replay"), "ReplayRoute"),
});

/** The menu stays, so there is always a way out. */
const Broken = ({ error }: ErrorComponentProps) => <Failed title={tr("Something broke on this page")} error={error instanceof Error ? error : new Error(String(error))} retry={() => void router.invalidate()} />;

const router = createRouter({
  routeTree: root.addChildren([projects, bench, setup, traces, replay, account, team, joinTeam, share, welcome]),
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

// Every action that fails says so in a toast, unless the page itself does. The same error
// twice shows once.
const client = createClient(({ message }, { meta }) => {
  const text = message.charAt(0).toUpperCase() + message.slice(1);
  const title = meta?.failed;
  if (typeof title === "string") toast.error(title, { id: message, description: text });
  else toast.error(text, { id: message });
});

onLang(() => void sync.languageChanged(client));

function Toasts() {
  useLang();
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
