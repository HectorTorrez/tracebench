import type { ReactNode } from "react";
import type { Span, Trace } from "./api";
import { tr } from "./i18n";
import { Icon, type IconName } from "./ui";

export type Decision = { thought?: string; call?: { name: string; args: Record<string, unknown> }; reply?: string };

export function parse<T>(text: string): T | null {
  try {
    return JSON.parse(text) as T;
  } catch {
    return null;
  }
}

/** JSON with line breaks, or the text as it came. */
export const pretty = (text: string) => {
  const v = parse<unknown>(text);
  return v !== null && typeof v === "object" ? JSON.stringify(v, null, 2) : text;
};

const ICONS: Partial<Record<Span["kind"], IconName>> = { llm: "model", tool: "tool", agent: "agent" };

export const StepIcon = ({ span, wrong }: { span: Span; wrong: boolean }) => <Icon name={wrong ? "fail" : ICONS[span.kind] ?? "other"} />;

/** The demo root only wraps the run, so its steps start at the first real one. */
export const firstStep = (trace: Trace) => (trace.source === "demo" ? 1 : 0);

/** One line that says what a step did. */
export function describe(s: Span, demo: boolean): ReactNode {
  if (s.kind === "tool") return <>{tr("Ran")} <code>{s.name.replace("execute_tool ", "")}</code></>;
  if (demo && s.kind === "llm") {
    const d = parse<Decision>(s.output);
    if (d?.call) return <>{tr("Decided to use")} <code>{d.call.name}</code></>;
    return d?.reply ? tr("Replied to the user") : tr("Stopped without a reply");
  }
  if (demo && s.name === "reply") return s.status === "error" ? tr("The agent failed") : tr("Replied to the user");
  if (s.kind === "llm") return <>{tr("Asked the model")} <code>{s.name.replace("chat ", "")}</code></>;
  return s.name;
}
