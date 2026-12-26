import { useRouter } from "@tanstack/react-router";
import { Dialog as DialogPrimitive } from "radix-ui";
import { type KeyboardEvent, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { ago } from "./api";
import { useConfig, useLogout } from "./data/account";
import { useProjects } from "./data/projects";
import { useFoundTraces } from "./data/traces";
import { lang, setLang, tr } from "./i18n";
import { matches } from "./text";
import { setTheme, useTheme } from "./theme";
import { Icon, type IconName } from "./ui";

type Item = { id: string; label: string; hints?: string[]; icon: IconName; group: string; words?: string; run: () => void };

/** Finds any page, project or trace by typing, and does the usual things without the mouse. */
export default function Palette({ onClose }: { onClose: () => void }) {
  const router = useRouter();
  const config = useConfig();
  const logout = useLogout();
  const theme = useTheme();
  const [open, setOpen] = useState(true);
  const [search, setSearch] = useState("");
  const [settled, setSettled] = useState("");
  const [at, setAt] = useState(0);
  const list = useRef<HTMLDivElement>(null);
  const id = useId();
  useEffect(() => {
    const t = setTimeout(() => setSettled(search.trim()), 150);
    return () => clearTimeout(t);
  }, [search]);
  const projects = useProjects();
  const found = useFoundTraces(settled);

  const go = (to: () => Promise<void>) => () => void to();
  const pages = tr("Go to");
  const actions = tr("Actions");
  const all: Item[] = [
    ...(projects.data ?? []).map((p): Item => ({
      id: `p-${p.id}`, label: p.name, icon: "projects", group: tr("Projects"),
      run: go(() => router.navigate({ to: "/projects/$id", params: { id: p.id } })),
    })),
    { id: "home", label: tr("Projects"), icon: "projects", group: pages, run: go(() => router.navigate({ to: "/" })) },
    { id: "traces", label: tr("Traces from your agents"), icon: "traces", group: pages, run: go(() => router.navigate({ to: "/traces" })) },
    { id: "runs", label: tr("Traces from test runs"), icon: "traces", group: pages, run: go(() => router.navigate({ to: "/traces", search: { view: "runs" } })) },
    { id: "team", label: config?.accounts ? tr("Team & CI") : tr("CI & Sharing"), icon: "team", group: pages, run: go(() => router.navigate({ to: "/team" })) },
    ...(config?.user ? [{ id: "account", label: tr("Account"), icon: "account", group: pages, run: go(() => router.navigate({ to: "/account" })) } satisfies Item] : []),
    { id: "new", label: tr("New project"), icon: "plus", group: actions, run: go(() => router.navigate({ to: "/", search: { create: true } })) },
    {
      id: "sidebar",
      label: localStorage.getItem("tracebench-sidebar-collapsed") === "1" ? tr("Expand sidebar") : tr("Collapse sidebar"),
      icon: localStorage.getItem("tracebench-sidebar-collapsed") === "1" ? "panelOpen" : "panelClose",
      group: actions,
      words: "sidebar menu barra lateral",
      run: () => dispatchEvent(new Event("tracebench:toggle-sidebar")),
    },
    ...(["light", "dark", "system"] as const).filter((t) => t !== theme).map((t): Item => ({
      id: t, label: { light: tr("Use the light theme"), dark: tr("Use the dark theme"), system: tr("Use the system's theme") }[t], icon: t, group: actions, words: "theme tema", run: () => setTheme(t),
    })),
    { id: "lang", label: lang === "es" ? "Switch to English" : "Cambiar a español", icon: "language", group: actions, words: "language idioma", run: () => setLang(lang === "es" ? "en" : "es") },
    ...(config?.user ? [{ id: "logout", label: tr("Sign out"), icon: "logout", group: actions, words: "logout cerrar sesion salir", run: () => logout.mutate() } satisfies Item] : []),
  ];
  const items = [
    ...all.filter((i) => search.trim() === "" || matches(`${i.label} ${i.group} ${i.words ?? ""}`, search.trim())),
    ...(search.trim().length > 1 ? found.data ?? [] : []).map((t): Item => ({
      id: `t-${t.id}`, label: t.name || tr("Unnamed run"), hints: [projects.data?.find((p) => p.id === t.projectId)?.name ?? "", ago(t.createdAt)].filter(Boolean), icon: "traces", group: tr("Traces"),
      run: go(() => router.navigate({ to: "/traces/$id", params: { id: t.id } })),
    })),
  ];
  const active = Math.min(at, items.length - 1);
  useLayoutEffect(() => {
    list.current?.querySelector("[aria-selected=true]")?.scrollIntoView({ block: "nearest" });
  }, [active, search]);

  const choose = (item?: Item) => {
    if (!item) return;
    setOpen(false);
    onClose();
    item.run();
  };
  const onKey = (e: KeyboardEvent) => {
    if (e.nativeEvent.isComposing) return;
    const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
    if (step && items.length > 0) setAt((active + step + items.length) % items.length);
    else if (e.key === "Home") setAt(0);
    else if (e.key === "End") setAt(items.length - 1);
    else if (e.key === "Enter") choose(items[active]);
    else return;
    e.preventDefault();
  };

  return (
    <DialogPrimitive.Root open={open} onOpenChange={(to) => {
      if (to) return;
      setOpen(false);
      onClose();
    }}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="palette-shade" />
        <DialogPrimitive.Content className="palette" aria-describedby={undefined}>
          <DialogPrimitive.Title className="sr-only">{tr("Search or run a command")}</DialogPrimitive.Title>
          <label className="palette-search">
            <Icon name="search" />
            <input
              autoFocus
              role="combobox"
              aria-expanded="true"
              aria-controls={`${id}-list`}
              aria-activedescendant={items[active] ? `${id}-${items[active].id}` : undefined}
              aria-label={tr("Search or run a command")}
              placeholder={tr("Search projects, traces and actions…")}
              spellCheck={false}
              autoComplete="off"
              value={search}
              onChange={(e) => {
                setSearch(e.target.value);
                setAt(0);
              }}
              onKeyDown={onKey}
            />
          </label>
          <div className="palette-list" role="listbox" id={`${id}-list`} aria-label={tr("Results")} ref={list}>
            {items.map((item, i) => (
              <div key={item.id} role="presentation">
                {items[i - 1]?.group !== item.group && <p role="presentation">{item.group}</p>}
                <div role="option" id={`${id}-${item.id}`} aria-selected={i === active} onPointerMove={() => i !== active && setAt(i)} onClick={() => choose(item)}>
                  <Icon name={item.icon} /><span>{item.label}</span>{item.hints?.map((h) => <small key={h}>{h}</small>)}
                </div>
              </div>
            ))}
            {items.length === 0 && <p className="palette-none" role="status">{found.isFetching || settled !== search.trim() ? tr("Searching…") : tr("Nothing matches that search.")}</p>}
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
