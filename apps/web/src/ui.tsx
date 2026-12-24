import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import {
  CheckIcon, ChevronLeftIcon, ChevronRightIcon, CircleIcon, CopyIcon, DownloadIcon, FolderIcon, LanguagesIcon, ListTreeIcon, MonitorIcon, MoonIcon, PauseIcon, PlayIcon, PlusIcon, SearchIcon, Share2Icon, SparkleIcon, SunIcon, Trash2Icon, UploadIcon, UserIcon, UsersIcon, WrenchIcon, XIcon,
} from "lucide-react";
import { Slot } from "radix-ui";
import { type ComponentProps, type ReactNode, useEffect, useId, useRef, useState } from "react";
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { RadioGroupItem } from "@/components/ui/radio-group";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { type Config, hostOf } from "./api";
import { useConfig } from "./data/account";
import { tr, plural } from "./i18n";

const ICONS = {
  projects: FolderIcon, traces: ListTreeIcon, account: UserIcon, team: UsersIcon, share: Share2Icon,
  pass: CheckIcon, fail: XIcon, plus: PlusIcon,
  prev: ChevronLeftIcon, next: ChevronRightIcon, play: PlayIcon, pause: PauseIcon,
  search: SearchIcon, light: SunIcon, dark: MoonIcon, system: MonitorIcon, language: LanguagesIcon,
  copy: CopyIcon, download: DownloadIcon, upload: UploadIcon, trash: Trash2Icon,
  model: SparkleIcon, tool: WrenchIcon, other: CircleIcon,
} as const;
export type IconName = keyof typeof ICONS;

export function Icon({ name }: { name: IconName }) {
  const Shape = ICONS[name];
  return <Shape className="icon" aria-hidden="true" />;
}

/** The first letter of a project, to tell one from another in a list. The style draws it, so
 * it isn't part of the heading's text, which names the browser tab. */
export const ProjectMark = ({ name }: { name: string }) => <i className="project-mark" aria-hidden="true" data-letter={[...name.trim()][0]?.toUpperCase()} />;

/** How this keyboard names its keys. */
export const KEYS = /Mac|iPhone|iPad/.test(navigator.platform) ? { command: "⌘", run: "⌘↵" } : { command: "Ctrl ", run: "Ctrl ↵" };

/** A few options of which one is on, such as a filter. */
export function Segments<T extends string>({ label, value, onChange, options }: {
  label: string;
  value: T;
  onChange: (value: T) => void;
  options: { value: T; label: ReactNode; name?: string; count?: number }[];
}) {
  return (
    <div className="segments" role="group" aria-label={label}>
      {options.map((o) => (
        <button key={o.value} type="button" aria-pressed={o.value === value} aria-label={o.name} title={o.name} onClick={() => onChange(o.value)}>
          {o.label}{o.count !== undefined && <span>{o.count}</span>}
        </button>
      ))}
    </div>
  );
}

export function Status({ ok, children }: { ok: boolean; children?: ReactNode }) {
  return <Badge variant={ok ? "success" : "failure"} className="text-[13px]"><Icon name={ok ? "pass" : "fail"} />{children ?? (ok ? tr("Passed") : tr("Failed"))}</Badge>;
}

/** One block per test: passing, failing, and not run as it is now. */
export function Score({ passing, current, cases }: { passing: number; current: number; cases: number }) {
  const label = tr("{0} of {1} passing", passing, plural(cases, "test"));
  // Too many blocks would be too thin to see, so each kind is one as wide as its share.
  if (cases > 40) {
    const parts = [["pass", passing], ["fail", current - passing], ["none", cases - current]] as const;
    return <span className="score" data-many role="img" aria-label={label}>{parts.map(([state, n]) => n > 0 && <i key={state} data-state={state} style={{ flexGrow: n }} />)}</span>;
  }
  return (
    <span className="score" role="img" aria-label={label}>
      {Array.from({ length: cases }, (_, i) => <i key={i} data-state={i < passing ? "pass" : i < current ? "fail" : "none"} />)}
    </span>
  );
}

/** Text to paste somewhere else. */
export function Copy({ text }: { text: string }) {
  const [copied, setCopied] = useState<"yes" | "selected">();
  const pre = useRef<HTMLPreElement>(null);
  useEffect(() => {
    if (!copied) return;
    const t = setTimeout(() => setCopied(undefined), 3_000);
    return () => clearTimeout(t);
  }, [copied]);
  const copy = () => {
    // Browsers only give the clipboard to localhost and https, so elsewhere the text is left selected.
    const select = () => {
      getSelection()?.selectAllChildren(pre.current!);
      setCopied("selected");
    };
    if (navigator.clipboard) navigator.clipboard.writeText(text).then(() => setCopied("yes"), select);
    else select();
  };
  return (
    <div className="copy">
      <pre ref={pre}>{text}</pre>
      <Button type="button" variant="outline" size="sm" onClick={copy}>
        <span aria-live="polite">{copied === "yes" ? tr("Copied") : copied ? tr("Selected") : tr("Copy")}</span>
      </Button>
    </div>
  );
}

export function Page({ title, about, actions, children }: { title: string; about?: ReactNode; actions?: ReactNode; children: ReactNode }) {
  return (
    <>
      <header className="page-head">
        <div>
          <h1>{title}</h1>
          {about && <p>{about}</p>}
        </div>
        {actions && <div className="actions">{actions}</div>}
      </header>
      {children}
    </>
  );
}

/** The simulated model only knows the examples. */
export const canRun = (p: { example?: string; agentUrl?: string }, config: Config) => !config.simulated || !!p.example || !!p.agentUrl;

export type Tab = "cases" | "tools" | "settings";

/** What every screen of a project has on top. */
export function ProjectHead({ id, name, example, agentUrl, cases, tools, filePath, promptFile }: {
  id: string; name: string; example?: string; agentUrl?: string; cases: number; tools: number; filePath?: string; promptFile?: string;
}) {
  const config = useConfig();
  const runner = agentUrl ? tr("your agent at {0}", hostOf(agentUrl)) : config?.simulated ? tr("the simulated model") : config?.model;
  const tab = (to: Tab, label: string, n?: number) => (
    <Link to="/projects/$id/setup" params={{ id }} search={{ tab: to }} activeOptions={{ includeSearch: true }}>
      {label}{n !== undefined && <span className="count">{n}</span>}
    </Link>
  );
  return (
    <header className="project-head">
      <p className="crumb"><Link to="/">{tr("Projects")}</Link>{filePath && <> / <code className="file-tag">{filePath}</code>{promptFile && <> · <code className="file-tag">{promptFile}</code></>}</>}</p>
      <h1><ProjectMark name={name} />{name}</h1>
      <p>{example ? `${tr("Example project.")} ` : ""}{config && !canRun({ example, agentUrl }, config) ? tr("Nothing can run these tests yet.") : runner && tr("Tests run on {0}.", runner)}</p>
      <nav className="tabs" aria-label={tr("Project")}>
        <Link to="/projects/$id" params={{ id }} activeOptions={{ exact: true }}>{tr("Results")}</Link>
        {tab("cases", tr("Tests"), cases)}
        {tab("tools", tr("Tools"), tools)}
        {tab("settings", tr("Settings"))}
      </nav>
    </header>
  );
}

export function Empty({ title, children, actions }: { title: string; children: ReactNode; actions?: ReactNode }) {
  return (
    <div className="empty">
      <h2>{title}</h2>
      <p>{children}</p>
      {actions && <div className="actions">{actions}</div>}
    </div>
  );
}

/**
 * A dialog that is open while it is on the page. It closes itself first and calls onClose
 * when it is out of sight, so it leaves the same way in every place that uses it.
 */
export function Modal({ title, wide, onClose, children }: { title: string; wide?: boolean; onClose: () => void; children: ReactNode }) {
  const [open, setOpen] = useState(true);
  const [opener] = useState(() => document.activeElement);
  const typed = useRef(false);
  const close = async () => {
    if (typed.current && !(await confirm({ title: tr("Close without finishing?"), text: tr("What you wrote here will be lost."), action: tr("Close"), danger: true }))) return;
    setOpen(false);
  };
  return (
    <Dialog open={open} onOpenChange={(to) => !to && void close()}>
      <DialogContent
        showCloseButton={false}
        aria-describedby={undefined}
        className={cn("max-h-[calc(100dvh-48px)] gap-0 overflow-y-auto bg-card p-0", wide ? "sm:max-w-[860px]" : "sm:max-w-[600px]")}
        // A click outside, such as on a toast, must not lose what was typed.
        onInteractOutside={(e) => e.preventDefault()}
        onInput={() => {
          typed.current = true;
        }}
        onCloseAutoFocus={(e) => {
          e.preventDefault();
          if (opener instanceof HTMLElement) opener.focus();
          onClose();
        }}
      >
        <DialogHeader className="sticky top-0 z-10 flex-row items-center justify-between border-b text-left bg-card py-3 pr-3 pl-6">
          <DialogTitle>{title}</DialogTitle>
          <DialogClose asChild><Button type="button" variant="ghost" size="icon-sm" aria-label={tr("Close")}><XIcon /></Button></DialogClose>
        </DialogHeader>
        {children}
      </DialogContent>
    </Dialog>
  );
}

/** A button that closes the Modal around it. */
export const ModalClose = ({ children, ...props }: ComponentProps<typeof Button>) => (
  <DialogClose asChild><Button type="button" {...props}>{children}</Button></DialogClose>
);

/** An option with an explanation. Goes inside a RadioGroup. */
export function Choice({ value, title, children }: { value: string; title: string; children: ReactNode }) {
  const id = useId();
  return (
    <label className="choice" htmlFor={id}>
      <RadioGroupItem id={id} value={value} />
      <span><strong>{title}</strong><span>{children}</span></span>
    </label>
  );
}

/** A label over one control, which receives the id that ties them. */
export function Field({ label, hint, required, error, children }: {
  label: string;
  hint?: string;
  required?: boolean;
  error?: string;
  children: ReactNode;
}) {
  const id = useId();
  const described = [hint && `${id}-hint`, error && `${id}-error`].filter(Boolean).join(" ") || undefined;
  return (
    <div className="field">
      <Label htmlFor={id} data-required={required || undefined}>{label}</Label>
      <Slot.Root id={id} aria-describedby={described} aria-invalid={error ? true : undefined}>{children}</Slot.Root>
      {error && <p id={`${id}-error`} className="error" role="alert">{error}</p>}
      {hint && <p id={`${id}-hint`} className="fine">{hint}</p>}
    </div>
  );
}

/** A select. Option values can't be empty. */
export function Picker({ value, onChange, options, ...trigger }: {
  value: string;
  onChange: (value: string) => void;
  options: { value: string; label: string; disabled?: boolean }[];
} & Omit<ComponentProps<typeof SelectTrigger>, "value" | "onChange" | "children">) {
  return (
    // Inside a form, Radix reports "" when the options change.
    <Select value={value} onValueChange={(v) => v && onChange(v)}>
      <SelectTrigger {...trigger} className={cn("w-full", trigger.className)}><SelectValue /></SelectTrigger>
      <SelectContent position="popper" align="start">
        {options.map((o) => <SelectItem key={o.value} value={o.value} disabled={o.disabled}>{o.label}</SelectItem>)}
      </SelectContent>
    </Select>
  );
}

type Question = { title: string; text: string; action: string; danger?: boolean };
let ask: (q: Question & { answer: (yes: boolean) => void }) => void;

/** Asks before something that can't be undone. Needs <Confirm /> on the page. */
export const confirm = (q: Question) => new Promise<boolean>((answer) => ask({ ...q, answer }));

export function Confirm() {
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState<Parameters<typeof ask>[0]>();
  const opener = useRef<Element | null>(null);
  useEffect(() => {
    ask = (next) => {
      opener.current = document.activeElement;
      setQ(next);
      setOpen(true);
    };
  }, []);
  // The first answer counts, so closing after the action changes nothing.
  return (
    <AlertDialog open={open} onOpenChange={(to) => {
      if (!to) q?.answer(false);
      setOpen(to);
    }}>
      <AlertDialogContent onCloseAutoFocus={(e) => {
        e.preventDefault();
        if (opener.current instanceof HTMLElement) opener.current.focus();
      }}>
        <AlertDialogHeader>
          <AlertDialogTitle>{q?.title}</AlertDialogTitle>
          <AlertDialogDescription>{q?.text}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{tr("Cancel")}</AlertDialogCancel>
          <AlertDialogAction variant={q?.danger ? "destructive" : "default"} onClick={() => q?.answer(true)}>{q?.action}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
