import "@fontsource-variable/inter-tight";
import "@fontsource/ibm-plex-mono/latin-400.css";
import "@fontsource/ibm-plex-mono/latin-500.css";
import "./styles.css";
import { QueryClientProvider } from "@tanstack/react-query";
import { createRootRoute, createRoute, createRouter, type ErrorComponentProps, lazyRouteComponent, Link, Outlet, RouterProvider, useRouterState } from "@tanstack/react-router";
import { Popover, Tooltip } from "radix-ui";
import { Component, type ComponentType, type CSSProperties, lazy, type PointerEvent as ReactPointerEvent, type ReactNode, StrictMode, Suspense, useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { parseSearch, stringifySearch } from "./search";
import { toast } from "sonner";
import { Toaster } from "@/components/ui/sonner";
import { useConfig, useConfigQuery, useLogout, useSwitchTeam } from "./data/account";
import { createClient } from "./data/client";
import { sync } from "./data/sync";
import { projectQuery, useProjects } from "./data/projects";
import { traceQuery } from "./data/traces";
import { Failed } from "./Failed";
import { Loading } from "./Loading";
import { ProjectsPage } from "./Projects";
import { OutOfDate, Refreshing } from "./QueryState";
import { setTheme, useTheme } from "./theme";
import { Confirm, Hint, Icon, KEYS, Picker, Segments, type Tab, Tip } from "./ui";
import { tr, lang, onLang, setLang, useLang, type Lang } from "./i18n";

const Palette = lazy(() => import("./Palette"));
const Landing = lazy(() => import("./landing/Landing").then((m) => ({ default: m.Landing })));
const SignIn = lazy(() => import("./landing/Landing").then((m) => ({ default: m.SignIn })));

function Shell() {
  useLang();
  const path = useRouterState({ select: (s) => (s.resolvedLocation ?? s.location).pathname });
  return path.startsWith("/share/") || path === "/welcome" ? <Outlet /> : <App />;
}

const SIDE_COLLAPSED_KEY = "tracebench-sidebar-collapsed";
const SIDE_WIDTH_KEY = "tracebench-sidebar-width";
const SIDE_DEFAULT_W = 248;
const SIDE_MIN_W = 196;
const SIDE_MAX_W = 340;
const SIDE_COLLAPSED_W = 60;

function readStorage(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function writeStorage(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {}
}

function readSideWidth() {
  const n = Number(readStorage(SIDE_WIDTH_KEY));
  return Number.isFinite(n) && n >= SIDE_MIN_W && n <= SIDE_MAX_W ? n : SIDE_DEFAULT_W;
}

function App() {
  const { data: config, error, refetch } = useConfigQuery();
  const home = useRouterState({ select: (s) => s.location.pathname === "/" });
  const [collapsed, setCollapsed] = useState(() => readStorage(SIDE_COLLAPSED_KEY) === "1");
  const [sideWidth, setSideWidth] = useState(readSideWidth);
  const [resizing, setResizing] = useState(false);
  const stopResizeRef = useRef<(() => void) | null>(null);

  useEffect(() => () => stopResizeRef.current?.(), []);

  const toggleCollapsed = () => {
    setCollapsed((was) => {
      const next = !was;
      writeStorage(SIDE_COLLAPSED_KEY, next ? "1" : "0");
      return next;
    });
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "b" && !isTyping(e.target)) {
        e.preventDefault();
        toggleCollapsed();
      }
    };
    const onToggle = () => toggleCollapsed();
    addEventListener("keydown", onKey);
    addEventListener("tracebench:toggle-sidebar", onToggle);
    return () => {
      removeEventListener("keydown", onKey);
      removeEventListener("tracebench:toggle-sidebar", onToggle);
    };
  }, []);

  const startResize = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (collapsed) return;
    e.preventDefault();
    const startX = e.clientX;
    const startW = sideWidth;
    setResizing(true);
    document.body.style.userSelect = "none";
    document.body.style.cursor = "col-resize";
    let latest = startW;
    const onMove = (ev: PointerEvent) => {
      latest = Math.round(Math.min(SIDE_MAX_W, Math.max(SIDE_MIN_W, startW + ev.clientX - startX)));
      setSideWidth(latest);
    };
    const cleanup = () => {
      setResizing(false);
      document.body.style.userSelect = "";
      document.body.style.cursor = "";
      removeEventListener("pointermove", onMove);
      removeEventListener("pointerup", onUp);
      stopResizeRef.current = null;
    };
    const onUp = () => {
      cleanup();
      writeStorage(SIDE_WIDTH_KEY, String(latest));
    };
    stopResizeRef.current = cleanup;
    addEventListener("pointermove", onMove);
    addEventListener("pointerup", onUp);
  };

  if (!config && error) return <main className="alone"><Failed title={tr("Couldn't open TraceBench")} error={error} retry={() => void refetch()} /></main>;
  if (!config) return <main className="alone"><Loading /></main>;
  if (config.accounts && !config.user) return <Suspense>{home ? <Landing /> : <SignIn />}</Suspense>;

  const teamLabel = config.accounts ? tr("Team & CI") : tr("CI & Sharing");
  const shellStyle = { "--side-w": `${collapsed ? SIDE_COLLAPSED_W : sideWidth}px` } as CSSProperties;

  return (
    <div className="shell" data-collapsed={collapsed || undefined} data-resizing={resizing || undefined} style={shellStyle}>
      <aside className="side" aria-label={tr("Menu")}>
        <div className="side-head">
          <Brand collapsed={collapsed} />
          <Tip label={`${collapsed ? tr("Expand sidebar") : tr("Collapse sidebar")} (${KEYS.command}B)`} side={collapsed ? "right" : "bottom"}>
            <button
              type="button"
              className="side-toggle"
              aria-label={collapsed ? tr("Expand sidebar") : tr("Collapse sidebar")}
              aria-expanded={!collapsed}
              onClick={toggleCollapsed}
            >
              <Icon name={collapsed ? "panelOpen" : "panelClose"} />
            </button>
          </Tip>
        </div>
        <Search collapsed={collapsed} />
        {!collapsed && config.accounts && config.user && <TeamSwitcher />}
        <nav aria-label={tr("Main")}>
          <Tip label={tr("Projects")} enabled={collapsed}>
            <Link to="/" activeOptions={{ exact: true }}><Icon name="projects" /> <span>{tr("Projects")}</span></Link>
          </Tip>
          <Tip label={tr("Traces")} enabled={collapsed}>
            <Link to="/traces"><Icon name="traces" /> <span>{tr("Traces")}</span></Link>
          </Tip>
          <Tip label={teamLabel} enabled={collapsed}>
            <Link to="/team"><Icon name="team" /> <span>{teamLabel}</span></Link>
          </Tip>
          {config.user && (
            <Tip label={tr("Account")} enabled={collapsed}>
              <Link to="/account"><Icon name="account" /> <span>{tr("Account")}</span></Link>
            </Tip>
          )}
        </nav>
        {!collapsed && <SideProjects />}
        <div className="side-bottom">
          {!collapsed && (
            <div className="side-foot">
              {config.workspace && (
                <p title={config.workspace.root}>
                  <span>{tr("Local workspace")}</span>
                  <code>{config.workspace.name}</code>
                </p>
              )}
              <div>
                <span>{tr("Model")}{config.simulated && <Hint>{tr("The simulated model is free and always answers the same. Its times and costs are estimates.")}</Hint>}</span>
                <strong className="side-model">{config.simulated ? tr("Simulated") : config.model}</strong>
              </div>
            </div>
          )}
          {!collapsed && <Prefs />}
          {config.user && <UserMenu collapsed={collapsed} />}
        </div>
        {!collapsed && (
          <div
            className="side-resize"
            role="separator"
            aria-orientation="vertical"
            aria-label={tr("Resize sidebar")}
            onPointerDown={startResize}
            onDoubleClick={() => {
              setSideWidth(SIDE_DEFAULT_W);
              localStorage.setItem(SIDE_WIDTH_KEY, String(SIDE_DEFAULT_W));
            }}
          />
        )}
      </aside>
      <Content />
      <footer className="foot-prefs"><Language /><ThemePicker /></footer>
      <Refreshing />
      <OutOfDate />
    </div>
  );
}

function sectionOf(path: string, tab: string | undefined) {
  if (!path.startsWith("/projects/")) return "";
  if (!path.endsWith("/setup")) return tr("Results");
  return tab === "tools" ? tr("Tools") : tab === "settings" ? tr("Settings") : tr("Tests");
}

function Content() {
  const path = useRouterState({ select: (s) => (s.resolvedLocation ?? s.location).pathname });
  const tab = useRouterState({ select: (s) => (s.resolvedLocation ?? s.location).search.tab });
  const main = useRef<HTMLElement>(null);
  const seen = useRef(path);
  useEffect(() => {
    const update = () => {
      const h1 = main.current?.querySelector("h1");
      if (!h1) return;
      const title = [h1.textContent, sectionOf(path, tab), "TraceBench"].filter(Boolean).join(" · ");
      if (document.title !== title) document.title = title;
      if (seen.current === path) return;
      seen.current = path;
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

const Brand = ({ collapsed }: { collapsed?: boolean }) => (
  <Link to="/" className="brand" title={collapsed ? "TraceBench" : undefined}>
    <img src="/favicon.svg" alt="" width="24" height="24" />
    <span>TraceBench</span>
  </Link>
);

function UserMenu({ collapsed }: { collapsed: boolean }) {
  const config = useConfig();
  const logout = useLogout();
  const [open, setOpen] = useState(false);
  if (!config?.user) return null;
  const login = config.user.login;
  const initial = (login[0] ?? "?").toUpperCase();
  const modelLabel = config.simulated ? tr("Simulated") : config.model;
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Tip label={`@${login}`} enabled={collapsed && !open}>
        <Popover.Trigger asChild>
          <button type="button" className="user-trigger" aria-label={tr("Account menu")}>
            <span className="user-avatar" aria-hidden="true">{initial}</span>
            <span className="user-meta">
              <strong>@{login}</strong>
              <small>{modelLabel}</small>
            </span>
            <Icon name="chevrons" />
          </button>
        </Popover.Trigger>
      </Tip>
      <Popover.Portal>
        <Popover.Content
          className="user-popover"
          side={collapsed ? "right" : "top"}
          align={collapsed ? "end" : "start"}
          sideOffset={8}
          collisionPadding={12}
        >
          <div className="user-popover-head">
            <span className="user-avatar" aria-hidden="true">{initial}</span>
            <div>
              <strong>@{login}</strong>
              <small>{modelLabel}</small>
            </div>
          </div>
          <div className="user-popover-list">
            <Link to="/account" className="user-popover-item" onClick={() => setOpen(false)}>
              <Icon name="account" />
              <span>{tr("Account")}</span>
            </Link>
          </div>
          <div className="user-popover-sep" />
          <div className="user-popover-list">
            <button
              type="button"
              className="user-popover-item user-popover-danger"
              disabled={logout.isPending}
              onClick={() => logout.mutate()}
            >
              <Icon name="logout" />
              <span>{logout.isPending ? tr("Signing out…") : tr("Sign out")}</span>
            </button>
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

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

function Search({ collapsed }: { collapsed?: boolean }) {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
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
      <Tip label={`${tr("Search")} (${KEYS.command}K)`} enabled={!!collapsed}>
        <button type="button" className="side-search" onClick={() => setOpen(true)} aria-label={tr("Search")} aria-keyshortcuts="Meta+K Control+K">
          <Icon name="search" /><span>{tr("Search")}</span><kbd>{KEYS.command}K</kbd>
        </button>
      </Tip>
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
      {projects.data.map((p) => {
        const dot = p.current === 0 ? "idle" : p.passing === p.current ? "ok" : "bad";
        return (
          <Link key={p.id} to="/projects/$id" params={{ id: p.id }}>
            <i className="proj-dot" data-state={dot} aria-hidden="true" />
            <span>{p.name}</span>
          </Link>
        );
      })}
    </nav>
  );
}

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
  validateSearch: (s: Record<string, unknown>): { create?: true } => (String(s.create) === "true" ? { create: true } : {}),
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
  validateSearch: (s: Record<string, unknown>): { view?: "runs"; q?: string; status?: "failed" | "ok"; project?: string; service?: string; connect?: true } => ({
    ...(s.view === "runs" ? { view: "runs" } : {}),
    ...(text(s.q) ? { q: text(s.q) } : {}),
    ...(s.status === "failed" || s.status === "ok" ? { status: s.status } : {}),
    ...(text(s.project) ? { project: text(s.project) } : {}),
    ...(text(s.service) ? { service: text(s.service) } : {}),
    ...(String(s.connect) === "true" ? { connect: true } : {}),
  }),
  component: page(() => import("./Traces"), "TracesPage"),
});
const account = createRoute({ getParentRoute: () => root, path: "/account", component: page(() => import("./Account"), "AccountPage") });
const team = createRoute({ getParentRoute: () => root, path: "/team", component: page(() => import("./Team"), "TeamPage") });
const joinTeam = createRoute({ getParentRoute: () => root, path: "/join/$token", component: page(() => import("./Team"), "JoinTeamPage") });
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

const Broken = ({ error }: ErrorComponentProps) => <Failed title={tr("Something broke on this page")} error={error instanceof Error ? error : new Error(String(error))} retry={() => void router.invalidate()} />;

const router = createRouter({
  routeTree: root.addChildren([projects, bench, setup, traces, replay, account, team, joinTeam, share, welcome]),
  parseSearch,
  stringifySearch,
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

class RootErrorBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state: { error: Error | null } = { error: null };
  static getDerivedStateFromError(error: unknown) {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }
  render() {
    if (this.state.error) {
      return (
        <main className="alone">
          <Failed title={tr("Something broke on this page")} error={this.state.error} retry={() => location.reload()} />
        </main>
      );
    }
    return this.props.children;
  }
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <RootErrorBoundary>
      <QueryClientProvider client={client}>
        <Tooltip.Provider delayDuration={150}>
          <RouterProvider router={router} />
          <Confirm />
          <Toasts />
        </Tooltip.Provider>
      </QueryClientProvider>
    </RootErrorBoundary>
  </StrictMode>,
);
